package source

import (
	"context"
	"errors"
	"io"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

func (c *CloudClient) gpsBytes(ctx context.Context, r model.Resource, start, n int64, raw string) ([]byte, error) {
	b := make([]byte, n)
	err := retryRead(ctx, 2, func() error {
		var stream io.ReadCloser
		var err error
		if raw != "" {
			stream, err = c.downloadRange(ctx, raw, start, n)
		} else {
			stream, err = c.openRange(ctx, r, start, n)
		}
		if err != nil {
			return err
		}
		defer stream.Close()
		_, err = io.ReadFull(stream, b)
		return err
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (c *CloudClient) readGPS(ctx context.Context, r model.Resource, raw string) source.MetadataReading {
	return source.ReadMetadata(r, func(start, n int64) ([]byte, error) { return c.gpsBytes(ctx, r, start, n, raw) })
}

func (c *CloudClient) gpsLinks(ctx context.Context, rs []model.Resource) ([]string, error) {
	refs, err := c.originalRefs(ctx, rs)
	if err != nil {
		return nil, err
	}
	return c.mediaURLs(ctx, refs, original, false)
}

// ReadMetadataBatch keeps session preparation serialized, then shares the prepared
// cookie jar across independent bounded GETs. Results preserve input order.
func (c *CloudClient) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	out := make([]source.MetadataReading, len(rs))
	if len(rs) == 0 {
		return out
	}
	if len(rs) == 1 || workers == 1 {
		for i, r := range rs {
			if ctx.Err() != nil {
				out[i].Err = ctx.Err()
				continue
			}
			out[i] = c.readGPS(ctx, r, "")
			if apperr.Code(out[i].Err) == apperr.Login {
				for j := i + 1; j < len(out); j++ {
					out[j].Err = out[i].Err
				}
				break
			}
		}
		return out
	}
	c.galleryMu.Lock()
	urls, err := c.gpsLinks(ctx, rs)
	if err != nil {
		c.galleryMu.Unlock()
		// Isolate stale IDs or a server which only accepts smaller batches.
		var temp *cloud.TempError
		if ctx.Err() == nil && apperr.Code(err) != apperr.Login && !errors.As(err, &temp) {
			mid := len(rs) / 2
			left := c.ReadMetadataBatch(ctx, rs[:mid], workers)
			right := c.ReadMetadataBatch(ctx, rs[mid:], workers)
			return append(left, right...)
		}
		for i := range out {
			out[i].Err = err
		}
		return out
	}
	out = source.ReadBatch(ctx, rs, workers, func(ctx context.Context, i int, r model.Resource) source.MetadataReading {
		return c.readGPS(ctx, r, urls[i])
	})
	c.galleryMu.Unlock()
	for i := range out {
		if errors.Is(out[i].Err, errLinkRejected) && ctx.Err() == nil {
			out[i] = c.readGPS(ctx, rs[i], "")
		}
	}
	return out
}
