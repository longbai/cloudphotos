package baidu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

const pcs = "https://pcs.baidu.com/rest/2.0/pcs/"

// Validate the stored locator even when opening an old local snapshot.
func (c *Client) check(r model.Resource) error {
	dir := path.Dir(r.Locator)
	root, ok := strings.CutSuffix(dir, "/DCIM/Camera")
	if c.key == "" || r.SourceKey != c.key || !ok || device(root) == "" || !source.ValidRel(strings.TrimPrefix(r.Locator, "/")) || path.Base(r.Locator) != r.Name || source.MediaType(r.Name) == "" || r.Role != model.RoleOriginal || r.Size < 0 {
		return errors.New("invalid Baidu camera resource")
	}
	return nil
}

// Baidu applies the browser download limit to the whole original, even
// when only a small metadata range is requested.
func originalUserAgent(size int64) string {
	if size <= 50<<20 {
		return userAgent
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macOS"
	}
	return "cloudphotos (Go; " + platform + ")"
}

func (c *Client) original(ctx context.Context, r model.Resource, start, end int64) (io.ReadCloser, error) {
	if err := c.check(r); err != nil {
		return nil, err
	}
	if start < 0 || end < start || end > r.Size {
		return nil, errors.New("invalid media range")
	}
	if start == end {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	var interval string
	if start != 0 || end != r.Size {
		interval = fmt.Sprintf("bytes=%d-%d", start, end-1)
	}
	resp, err := c.get(ctx, pcs+"file", url.Values{"method": {"download"}, "app_id": {"266719"}, "path": {r.Locator}}, interval, originalUserAgent(r.Size))
	if err != nil {
		return nil, err
	}
	typ := strings.ToLower(resp.Header.Get("Content-Type"))
	valid := !strings.Contains(typ, "json") && !strings.HasPrefix(typ, "text/")
	if resp.StatusCode == http.StatusPartialContent {
		valid = valid && resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", start, end-1, r.Size)
	} else {
		valid = valid && interval == ""
	}
	if !valid || resp.ContentLength >= 0 && resp.ContentLength != end-start {
		resp.Body.Close()
		return nil, errors.New("Baidu returned an unexpected file or byte range")
	}
	return resp.Body, nil
}

func (c *Client) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	body, err := c.original(ctx, r, offset, r.Size)
	if err != nil {
		return nil, err
	}
	return cloud.RetryStream{ReadCloser: body, Msg: "interrupted Baidu Netdisk download"}, nil
}

func (c *Client) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	return source.ReadBatch(ctx, rs, workers, func(ctx context.Context, _ int, r model.Resource) source.MetadataReading {
		return c.readMetadata(ctx, r)
	})
}

func (c *Client) readMetadata(ctx context.Context, r model.Resource) source.MetadataReading {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	fetch := func(start, n int64) ([]byte, error) {
		body, err := c.original(ctx, r, start, start+n)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		data := make([]byte, n)
		_, err = io.ReadFull(body, data)
		return data, err
	}
	return source.ReadMetadata(r, fetch)
}

func (c *Client) Previews(ctx context.Context, rs []model.Resource, large bool) ([]cloud.Preview, error) {
	size := "360"
	if large {
		size = "1600"
	}
	results := make([]cloud.Preview, len(rs))
	for i, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := c.preview(ctx, r, size)
		if apperr.Code(err) == apperr.Login {
			return nil, err
		}
		results[i].Data, results[i].Err = data, err
	}
	return results, nil
}

func (c *Client) preview(ctx context.Context, r model.Resource, size string) ([]byte, error) {
	if err := c.check(r); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.get(ctx, pcs+"thumbnail", url.Values{"app_id": {"266719"}, "method": {"generate"}, "path": {r.Locator}, "width": {size}, "height": {size}, "quality": {"90"}}, "", userAgent)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return cloud.ReadJPEG(resp.Body, 12<<20, 32e6)
}
