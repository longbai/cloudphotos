package source

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

// Previews requests the web gallery's list or LCD rendition, never type 0.
// Preserve input order and per-item errors even when Huawei returns links out of order.
func (c *CloudClient) Previews(ctx context.Context, resources []model.Resource, large bool) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, 0, len(resources))
	kind := thumbnail
	if large {
		kind = largePreview
	}
	for chunk := range slices.Chunk(resources, 12) {
		part, err := c.previewsChunk(ctx, chunk, kind)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

func (c *CloudClient) previewsChunk(ctx context.Context, rs []model.Resource, kind rendition) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, len(rs))
	var refs []galleryRef
	positions := map[string][]int{}
	for i, r := range rs {
		ref, err := c.resourceRef(r)
		if err != nil {
			out[i].Err = err
			continue
		}
		if positions[ref.UniqueID] == nil {
			refs = append(refs, ref)
		}
		positions[ref.UniqueID] = append(positions[ref.UniqueID], i)
	}
	if len(refs) == 0 {
		return out, nil
	}
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	active := refs[:0]
	for _, ref := range refs {
		f := files[ref.UniqueID]
		valid := positions[ref.UniqueID][:0]
		for _, i := range positions[ref.UniqueID] {
			if rs[i].Locator != f.AlbumID+"|"+f.UniqueID || !f.matches(rs[i]) {
				out[i].Err = fmt.Errorf("cloud file changed; rescan before previewing")
			} else {
				valid = append(valid, i)
			}
		}
		if len(valid) > 0 {
			positions[ref.UniqueID] = valid
			ref.FileName = f.FileName
			active = append(active, ref)
		}
	}
	// Retry only rejected links, after both workers have finished.
	for retrying := false; len(active) > 0; retrying = true {
		urls, err := c.mediaURLs(ctx, active, kind, retrying)
		if err != nil && !retrying {
			return nil, err
		}
		source.ParallelFor(len(active), 2, func(i int) {
			indices := positions[active[i].UniqueID]
			var result cloud.Preview
			switch {
			case err != nil:
				result.Err = fmt.Errorf("%w; preview link refresh failed: %v", out[indices[0]].Err, err)
			case urls[i] == "":
				result.Err = fmt.Errorf("preview unavailable")
			default:
				result.Data, result.Err = c.previewJPEG(ctx, urls[i], kind == largePreview)
			}
			for _, index := range indices {
				out[index] = result
			}
		})
		if retrying || ctx.Err() != nil {
			break
		}
		retry := active[:0]
		for _, ref := range active {
			if errors.Is(out[positions[ref.UniqueID][0]].Err, errLinkRejected) {
				retry = append(retry, ref)
			}
		}
		active = retry
	}
	return out, nil
}

func (c *CloudClient) previewJPEG(ctx context.Context, url string, large bool) ([]byte, error) {
	rc, err := c.download(ctx, url, 0)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	limit := int64(2 << 20)
	if large {
		limit = 12 << 20
	}
	return cloud.ReadJPEG(rc, limit, 16e6)
}
