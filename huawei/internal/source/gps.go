package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

func (c *CloudClient) gpsBytes(ctx context.Context, r model.Resource, start, n int64, raw string) ([]byte, error) {
	b := make([]byte, n)
	for attempt := 0; ; attempt++ {
		var stream io.ReadCloser
		var err error
		if raw != "" {
			stream, err = c.downloadRange(ctx, raw, start, n)
		} else {
			stream, err = c.openRange(ctx, r, start, n)
		}
		if err == nil {
			_, err = io.ReadFull(stream, b)
			stream.Close()
			if err == nil {
				return b, nil
			}
		}
		var tmp *cloudTempErr
		if attempt >= 2 || !errors.As(err, &tmp) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(max(time.Second<<attempt, tmp.retryAfter)):
		}
	}
}

// GPS reads bounded ranges only. An error leaves this resource eligible for retry.
func (c *CloudClient) GPS(ctx context.Context, r model.Resource) (*float64, *float64, error) {
	x := c.readGPS(ctx, r, "")
	return x.Lat, x.Lon, x.Err
}
func (c *CloudClient) readGPS(ctx context.Context, r model.Resource, raw string) source.MetadataReading {
	return source.ReadMetadata(r, func(start, n int64) ([]byte, error) { return c.gpsBytes(ctx, r, start, n, raw) })
}
func (c *CloudClient) gpsLinks(ctx context.Context, rs []model.Resource) ([]string, error) {
	refs := make([]galleryRef, len(rs))
	for i, r := range rs {
		album, id, ok := strings.Cut(r.Locator, "|")
		if !ok || album == "" || id == "" || r.SourceKey != c.key {
			return nil, fmt.Errorf("invalid GPS resource")
		}
		refs[i] = galleryRef{AlbumID: album, UniqueID: id}
	}
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	for i, ref := range refs {
		f := files[ref.UniqueID]
		r := rs[i]
		if *f.Size != r.Size || r.SHA256 != "" && !strings.EqualFold(f.SHA256, r.SHA256) {
			return nil, fmt.Errorf("gallery changed during GPS scan")
		}
		refs[i].FileName = f.FileName
		refs[i].OwnerAndUniqueID = f.OwnerAndUniqueID
	}
	links, err := c.originalURLs(ctx, refs)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rs))
	for i, ref := range refs {
		out[i], err = links[ref.UniqueID].validated(rs[i].SHA256)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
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
		var temp *cloudTempErr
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
