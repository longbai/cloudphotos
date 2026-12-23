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
func (g *gallery) request(raw string) media.Request {
	return media.Request{Client: g.media, Label: "Xiaomi Cloud file", URL: raw, Trusted: mediaHost, Header: http.Header{"Accept-Encoding": {"identity"}}}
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
	res, err := g.request(ticket.URL).Do(ctx)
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
	req := g.request(d.URL)
	req.Form = url.Values{"meta": {d.Meta}}
	return req.Open(ctx, size, start, end)
}

func (g *gallery) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	if _, err := g.parse(r); err != nil {
		return nil, err
	}
	if offset < 0 || offset > r.Size {
		return nil, errors.New("invalid Xiaomi offset")
	}
	if offset == r.Size {
		return http.NoBody, nil
	}
	d, err := g.authorize(ctx, r)
	if err != nil {
		return nil, err
	}
	return g.open(ctx, d, r.Size, offset, r.Size)
}

func (g *gallery) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	return source.ReadBatch(ctx, rs, workers, func(ctx context.Context, _ int, r model.Resource) source.MetadataReading {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		d, err := g.authorize(ctx, r)
		if err != nil {
			return source.MetadataReading{Err: err}
		}
		return source.ReadStreamMetadata(r, func(start, end int64) (io.ReadCloser, error) { return g.open(ctx, d, r.Size, start, end) })
	})
}

func (g *gallery) Previews(ctx context.Context, rs []model.Resource, large bool) ([]media.Preview, error) {
	return source.PreviewBatch(ctx, rs, func(r model.Resource) ([]byte, error) { return g.preview(ctx, r, large) })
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
	return g.request(item.Data).JPEG(ctx, 16<<20)
}
