package apple2

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

type mediaLinks struct {
	original string
	thumb    string
	large    string
}

func (g *gallery) lookupLinks(ctx context.Context, id string) (mediaLinks, error) {
	var resp ckQueryResp
	err := g.ckQuery(ctx, map[string]any{
		"zoneID": map[string]string{"zoneName": "PrimarySync"},
		"query": map[string]any{
			"recordType": "CPLAsset",
			"filterBy": []map[string]any{{
				"fieldName":  "recordName",
				"comparator": "EQUALS",
				"fieldValue": map[string]string{"value": id},
			}},
		},
	}, &resp)
	if err != nil {
		return mediaLinks{}, err
	}
	var links mediaLinks
	for _, rec := range resp.Records {
		if rec.RecordType == "CPLAsset" && rec.RecordName != id {
			continue
		}
		if res, ok := rec.resource("resOriginalRes"); ok && links.original == "" {
			links.original = res.DownloadURL
		}
		if res, ok := rec.resource("resJPEGThumbRes"); ok && links.thumb == "" {
			links.thumb = res.DownloadURL
		}
		if res, ok := rec.resource("resJPEGMedRes"); ok && links.large == "" {
			links.large = res.DownloadURL
		}
	}
	return links, nil
}

func (g *gallery) openURL(ctx context.Context, raw string, size, start, end int64) (io.ReadCloser, error) {
	if start < 0 || end <= start || (size >= 0 && end > size) {
		return nil, errors.New("invalid iCloud byte range")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil || !trustedHost(req.URL) {
		return nil, errors.New("invalid iCloud download URL")
	}
	req.Header.Set("Accept-Encoding", "identity")
	interval := ""
	if start != 0 || (size >= 0 && end != size) {
		interval = fmt.Sprintf("bytes=%d-%d", start, end-1)
		req.Header.Set("Range", interval)
	}
	resp, err := g.media.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &cloud.TempError{Msg: "iCloud media request failed"}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, fmt.Errorf("iCloud media HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		delay := cloud.ParseRetryAfter(resp.Header.Get("Retry-After"))
		resp.Body.Close()
		return nil, &cloud.TempError{Msg: fmt.Sprintf("iCloud media HTTP %d", resp.StatusCode), RetryDelay: delay}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return nil, fmt.Errorf("iCloud media HTTP %d", resp.StatusCode)
	}
	typ := strings.ToLower(resp.Header.Get("Content-Type"))
	valid := (resp.StatusCode == http.StatusOK && interval == "") ||
		(resp.StatusCode == http.StatusPartialContent && resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", start, end-1, size))
	if !valid || strings.Contains(typ, "json") || strings.HasPrefix(typ, "text/") || (resp.ContentLength >= 0 && resp.ContentLength != end-start) {
		resp.Body.Close()
		return nil, errors.New("iCloud original size or byte range mismatch")
	}
	return cloud.RetryStream{ReadCloser: resp.Body, Msg: "interrupted iCloud download"}, nil
}

func (g *gallery) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	if g.key == "" || r.SourceKey != g.key || r.Role != model.RoleOriginal || r.Locator == "" {
		return nil, errors.New("invalid iCloud resource")
	}
	if offset < 0 || (r.Size >= 0 && offset > r.Size) {
		return nil, errors.New("invalid iCloud offset")
	}
	if r.Size >= 0 && offset == r.Size {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	links, err := g.lookupLinks(ctx, r.Locator)
	if err != nil {
		return nil, err
	}
	if links.original == "" {
		return nil, source.ErrNotFound
	}
	end := r.Size
	if end < 0 {
		if offset > 0 {
			return nil, errors.New("iCloud range download requires known original size")
		}
		end = 1<<62 - 1
	}
	return g.openURL(ctx, links.original, r.Size, offset, end)
}

func (g *gallery) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	return source.ReadBatch(ctx, rs, workers, func(ctx context.Context, _ int, r model.Resource) source.MetadataReading {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if r.Size <= 0 {
			return source.MetadataReading{Err: errors.New("unknown iCloud media size")}
		}
		links, err := g.lookupLinks(ctx, r.Locator)
		if err != nil {
			return source.MetadataReading{Err: err}
		}
		if links.original == "" {
			return source.MetadataReading{Err: source.ErrNotFound}
		}
		return source.ReadMetadata(r, func(start, n int64) ([]byte, error) {
			rc, err := g.openURL(ctx, links.original, r.Size, start, start+n)
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			buf := make([]byte, n)
			_, err = io.ReadFull(rc, buf)
			return buf, err
		})
	})
}

func (g *gallery) Previews(ctx context.Context, rs []model.Resource, large bool) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, len(rs))
	for i, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := g.preview(ctx, r, large)
		if apperr.Code(err) == apperr.Login {
			return nil, err
		}
		out[i].Data, out[i].Err = data, err
	}
	return out, nil
}

func (g *gallery) preview(ctx context.Context, r model.Resource, large bool) ([]byte, error) {
	if g.key == "" || r.SourceKey != g.key || r.Locator == "" {
		return nil, errors.New("invalid iCloud resource")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	links, err := g.lookupLinks(ctx, r.Locator)
	if err != nil {
		return nil, err
	}
	target := links.thumb
	if large && links.large != "" {
		target = links.large
	}
	if target == "" {
		return nil, errors.New("iCloud preview unavailable for this size")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil || !trustedHost(req.URL) {
		return nil, errors.New("invalid iCloud preview URL")
	}
	resp, err := g.media.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("iCloud preview request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("iCloud preview HTTP %d", resp.StatusCode)
	}
	return cloud.ReadJPEG(resp.Body, 16<<20, 32e6)
}
