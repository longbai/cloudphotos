package baidu

import (
	"context"
	"errors"
	"io"
	"net/url"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

const (
	pcs          = "https://pcs.baidu.com/rest/2.0/pcs/"
	pcsFile      = pcs + "file"
	pcsThumbnail = pcs + "thumbnail"
	pcsAppID     = "266719"
)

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
	req := c.request(pcsFile, url.Values{"method": {"download"}, "app_id": {pcsAppID}, "path": {r.Locator}}, originalUserAgent(r.Size))
	return req.Open(ctx, r.Size, start, end)
}

func (c *Client) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	return c.original(ctx, r, offset, r.Size)
}

func (c *Client) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	return source.ReadBatch(ctx, rs, workers, func(ctx context.Context, _ int, r model.Resource) source.MetadataReading {
		return c.readMetadata(ctx, r)
	})
}

func (c *Client) readMetadata(ctx context.Context, r model.Resource) source.MetadataReading {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return source.ReadStreamMetadata(r, func(start, end int64) (io.ReadCloser, error) { return c.original(ctx, r, start, end) })
}

func (c *Client) Previews(ctx context.Context, rs []model.Resource, large bool) ([]cloud.Preview, error) {
	size := "360"
	if large {
		size = "1600"
	}
	return source.PreviewBatch(ctx, rs, func(r model.Resource) ([]byte, error) { return c.preview(ctx, r, size) })
}

func (c *Client) preview(ctx context.Context, r model.Resource, size string) ([]byte, error) {
	if err := c.check(r); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	params := url.Values{"app_id": {pcsAppID}, "method": {"generate"}, "path": {r.Locator}, "width": {size}, "height": {size}, "quality": {"90"}}
	return c.request(pcsThumbnail, params, userAgent).JPEG(ctx, 12<<20)
}
