package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// Previews requests the web gallery's list or LCD rendition, never type 0.
// Preserve input order and per-item errors even when Huawei returns links out of order.
func (c *CloudClient) Previews(ctx context.Context, resources []model.Resource, large bool) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, len(resources))
	if len(resources) == 0 {
		return out, nil
	}
	const maxBatch = 12
	for start := 0; start < len(resources); start += maxBatch {
		end := min(start+maxBatch, len(resources))
		part, err := c.previewsChunk(ctx, resources[start:end], large)
		if err != nil {
			return nil, err
		}
		copy(out[start:end], part)
	}
	return out, nil
}

func (c *CloudClient) previewsChunk(ctx context.Context, resources []model.Resource, large bool) ([]cloud.Preview, error) {
	result := make([]cloud.Preview, len(resources))
	var refs []galleryRef
	var refIdx []int
	seen := map[string]int{}
	indexMap := make([]int, len(resources))
	for i := range indexMap {
		indexMap[i] = -1
	}
	for i, r := range resources {
		album, id, ok := strings.Cut(r.Locator, "|")
		if !ok || album == "" || id == "" || r.SourceKey != c.key {
			result[i].Err = fmt.Errorf("invalid preview resource")
			continue
		}
		if pos, dup := seen[id]; dup {
			indexMap[i] = pos
			continue
		}
		seen[id] = len(refs)
		indexMap[i] = len(refs)
		refs = append(refs, galleryRef{AlbumID: album, UniqueID: id})
		refIdx = append(refIdx, i)
	}
	if len(refs) == 0 {
		return result, nil
	}
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	var active []galleryRef
	activePos := map[int]int{}
	for k, ref := range refs {
		r := resources[refIdx[k]]
		f, ok := files[ref.UniqueID]
		if !ok {
			for i, pos := range indexMap {
				if pos == k {
					result[i].Err = fmt.Errorf("preview resource not found")
				}
			}
			continue
		}
		if r.Size >= 0 && *f.Size != r.Size || r.SHA256 != "" && !strings.EqualFold(f.SHA256, r.SHA256) {
			for i, pos := range indexMap {
				if pos == k {
					result[i].Err = fmt.Errorf("cloud file changed; rescan before previewing")
				}
			}
			continue
		}
		ref.FileName = f.FileName
		activePos[k] = len(active)
		active = append(active, ref)
	}
	if len(active) == 0 {
		return result, nil
	}
	batchRes, err := c.previewBatch(ctx, active, large, false)
	if err != nil {
		return nil, err
	}
	// A download link can expire independently of the account session.
	// Refresh only rejected links once, after both download workers finish.
	var retry []galleryRef
	var indices []int
	for i, item := range batchRes {
		if errors.Is(item.Err, errLinkRejected) {
			retry = append(retry, active[i])
			indices = append(indices, i)
		}
	}
	if len(retry) > 0 && ctx.Err() == nil {
		refreshed, err := c.previewBatch(ctx, retry, large, true)
		for j, i := range indices {
			if err != nil {
				batchRes[i].Err = fmt.Errorf("%w; preview link refresh failed: %v", batchRes[i].Err, err)
			} else {
				batchRes[i] = refreshed[j]
			}
		}
	}
	for i, k := range indexMap {
		if pos, ok := activePos[k]; ok {
			result[i] = batchRes[pos]
		}
	}
	return result, nil
}

// Called under galleryMu. Keep preparation, link lookup and GETs on the same jar.
func (c *CloudClient) previewBatch(ctx context.Context, refs []galleryRef, large, retry bool) ([]cloud.Preview, error) {
	if large || retry {
		if err := c.prepareDownload(ctx); err != nil {
			return nil, err
		}
	}
	kind, size := "1", 350
	if large {
		kind, size = "2", 1920
	}
	var reply struct {
		URLs []originalLink `json:"urlList"`
	}
	err := c.postJSON(ctx, c.endpoints.DownloadURL, map[string]any{"fileList": refs, "type": kind, "thumbType": "imgszexqu", "thumbWidth": size, "thumbHeight": size}, &reply)
	if err != nil {
		return nil, err
	}
	links := make(map[string]string, len(refs))
	for _, ref := range refs {
		links[ref.UniqueID] = ""
	}
	for _, u := range reply.URLs {
		if prev, ok := links[u.UniqueID]; !ok || prev != "" {
			return nil, fmt.Errorf("mismatched preview link")
		}
		links[u.UniqueID] = u.URL
	}
	result := make([]cloud.Preview, len(refs))
	jobs := make(chan int, len(refs))
	for i := range refs {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(2, len(refs)) {
		wg.Go(func() {
			for i := range jobs {
				url := links[refs[i].UniqueID]
				if url == "" {
					result[i].Err = fmt.Errorf("preview unavailable")
					continue
				}
				result[i].Data, result[i].Err = c.previewJPEG(ctx, url, large)
			}
		})
	}
	wg.Wait()
	return result, nil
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
