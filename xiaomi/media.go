package xiaomi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	media "github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

func mediaHost(u *url.URL) bool {
	h := u.Hostname()
	return u.Scheme == "https" && u.User == nil && u.Port() == "" && (strings.HasSuffix(h, ".micloud.mi.com") || strings.HasSuffix(h, ".mws.xiaomi.net") || strings.HasSuffix(h, ".mi-img.com"))
}

func mediaRedirect(req *http.Request, via []*http.Request) error {
	if !mediaHost(req.URL) || len(via) > 5 {
		return errors.New("invalid Xiaomi media redirect")
	}
	req.Header.Del("Referer")
	return nil
}

// Storage URLs already carry authorization. Keep the account cookie jar
// off these requests and never expose a signed URL in an error.
func (g *gallery) request(ctx context.Context, raw string, body url.Values, interval string) (*http.Response, error) {
	method := http.MethodGet
	var data io.Reader
	if body != nil {
		method = http.MethodPost
		data = strings.NewReader(body.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, data)
	if err != nil || !mediaHost(req.URL) {
		return nil, errors.New("invalid Xiaomi storage address")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept-Encoding", "identity")
	if interval != "" {
		req.Header.Set("Range", interval)
	}
	res, err := g.media.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &media.TempError{Msg: "Xiaomi Cloud file request failed"}
	}
	if res.StatusCode != 200 && res.StatusCode != 206 {
		retryAfter := media.ParseRetryAfter(res.Header.Get("Retry-After"))
		res.Body.Close()
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			return nil, &media.TempError{Msg: fmt.Sprintf("Xiaomi Cloud file HTTP %d", res.StatusCode), RetryDelay: retryAfter}
		}
		return nil, fmt.Errorf("Xiaomi Cloud file HTTP %d", res.StatusCode)
	}
	return res, nil
}

type locator struct {
	album, id string
	page      int
}

func (g *gallery) parse(r model.Resource) (locator, error) {
	var loc locator
	parts := strings.Split(r.Locator, "/")
	if g.key == "" || r.SourceKey != g.key || r.Role != model.RoleOriginal || r.Size <= 0 || len(parts) != 3 || !validID(parts[0]) || !validID(parts[2]) {
		return loc, errors.New("invalid Xiaomi resource")
	}
	page, err := strconv.Atoi(parts[1])
	if err != nil || page < 0 {
		return loc, errors.New("invalid Xiaomi page")
	}
	return locator{parts[0], parts[2], page}, nil
}

type download struct{ URL, Meta string }

func (g *gallery) authorize(ctx context.Context, r model.Resource) (download, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var link download
	loc, err := g.parse(r)
	if err != nil {
		return link, err
	}
	var ticket struct{ URL string }
	if err := g.api(ctx, "storage", url.Values{"id": {loc.id}}, &ticket); err != nil {
		return link, err
	}
	res, err := g.request(ctx, ticket.URL, nil, "")
	if err != nil {
		return link, err
	}
	defer res.Body.Close()
	// Xiaomi returns a JSONP wrapper. Decode just the object, never run script.
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	i, j := bytes.IndexByte(b, '{'), bytes.LastIndexByte(b, '}')
	if err != nil || i < 0 || j < i || json.Unmarshal(b[i:j+1], &link) != nil || link.Meta == "" || link.URL == "" {
		return download{}, errors.New("incomplete Xiaomi Cloud download ticket")
	}
	return link, nil
}

func (g *gallery) open(ctx context.Context, d download, size, start, end int64) (io.ReadCloser, error) {
	if start < 0 || end <= start || end > size {
		return nil, errors.New("invalid Xiaomi byte range")
	}
	interval := ""
	if start != 0 || end != size {
		interval = fmt.Sprintf("bytes=%d-%d", start, end-1)
	}
	res, err := g.request(ctx, d.URL, url.Values{"meta": {d.Meta}}, interval)
	if err != nil {
		return nil, err
	}
	typ := strings.ToLower(res.Header.Get("Content-Type"))
	valid := res.StatusCode == 200 && interval == ""
	if res.StatusCode == 206 {
		valid = res.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", start, end-1, size)
	}
	if !valid || strings.Contains(typ, "json") || strings.HasPrefix(typ, "text/") || (res.ContentLength >= 0 && res.ContentLength != end-start) {
		res.Body.Close()
		return nil, errors.New("Xiaomi Cloud original size or byte range mismatch")
	}
	return res.Body, nil
}

func (g *gallery) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	if _, err := g.parse(r); err != nil {
		return nil, err
	}
	if offset < 0 || offset > r.Size {
		return nil, errors.New("invalid Xiaomi offset")
	}
	if offset == r.Size {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	d, err := g.authorize(ctx, r)
	if err != nil {
		return nil, err
	}
	body, err := g.open(ctx, d, r.Size, offset, r.Size)
	if err != nil {
		return nil, err
	}
	return media.RetryStream{ReadCloser: body, Msg: "interrupted Xiaomi Cloud download"}, nil
}

func (g *gallery) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	return source.ReadBatch(ctx, rs, workers, func(ctx context.Context, _ int, r model.Resource) source.MetadataReading {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		d, err := g.authorize(ctx, r)
		if err != nil {
			return source.MetadataReading{Err: err}
		}
		return source.ReadMetadata(r, func(start, n int64) ([]byte, error) {
			b, err := g.open(ctx, d, r.Size, start, start+n)
			if err != nil {
				return nil, err
			}
			defer b.Close()
			buf := make([]byte, n)
			_, err = io.ReadFull(b, buf)
			return buf, err
		})
	})
}

func (g *gallery) Previews(ctx context.Context, rs []model.Resource, large bool) ([]media.Preview, error) {
	results := make([]media.Preview, len(rs))
	for i, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := g.preview(ctx, r, large)
		if apperr.Code(err) == apperr.Login {
			return nil, err
		}
		results[i].Data, results[i].Err = data, err
	}
	return results, nil
}

func (g *gallery) preview(ctx context.Context, r model.Resource, large bool) ([]byte, error) {
	loc, err := g.parse(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, ok := g.links[loc.id]; !ok {
		if g.links == nil {
			g.links = make(map[string]thumbnails)
		}
		if g.fetchedPages == nil {
			g.fetchedPages = make(map[string]bool)
		}
		for _, candidate := range []int{loc.page, loc.page + 1, loc.page - 1} {
			if candidate < 0 {
				continue
			}
			key := fmt.Sprintf("%s/%d", loc.album, candidate)
			if g.fetchedPages[key] {
				continue
			}
			page, err := g.list(ctx, loc.album, candidate)
			if err != nil {
				return nil, err
			}
			g.fetchedPages[key] = true
			for _, v := range page.Galleries {
				g.links[v.ID.String()] = v.thumbnails
			}
			if _, ok := g.links[loc.id]; ok || (candidate >= loc.page && *page.IsLastPage) {
				if _, ok := g.links[loc.id]; ok {
					break
				}
			}
		}
	}
	pair, ok := g.links[loc.id]
	if !ok {
		return nil, source.ErrNotFound
	}
	item := pair.Small
	if large {
		item = pair.Large
	}
	if item.Data == "" {
		return nil, errors.New("Xiaomi Cloud preview unavailable for this size")
	}
	if !item.IsURL {
		return media.ReadJPEG(base64.NewDecoder(base64.StdEncoding, strings.NewReader(item.Data)), 16<<20, 32e6)
	}
	res, err := g.request(ctx, item.Data, nil, "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return media.ReadJPEG(res.Body, 16<<20, 32e6)
}
