package source

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"io"
	"strings"
	"sync"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
)

// Preview is a derivative only. Never pass it to the original export pipeline.
type Preview struct {
	JPEG []byte
	Err  error
}

// Previews requests the web gallery's list or LCD rendition, never type 0.
// Preserve input order even when Huawei returns links out of order.
func (c *CloudClient) Previews(ctx context.Context, resources []model.Resource, large bool) ([]Preview, error) {
	if len(resources) == 0 || len(resources) > 12 {
		return nil, fmt.Errorf("expected 1 to 12 preview resources")
	}
	refs := make([]galleryRef, len(resources))
	for i, r := range resources {
		album, id, ok := strings.Cut(r.Locator, "|")
		if !ok || album == "" || id == "" || r.SourceKey != c.key {
			return nil, fmt.Errorf("invalid preview resource")
		}
		refs[i] = galleryRef{AlbumID: album, UniqueID: id}
	}
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	for i, ref := range refs {
		f, r := files[ref.UniqueID], resources[i]
		if r.Size >= 0 && *f.Size != r.Size || r.SHA256 != "" && !strings.EqualFold(f.SHA256, r.SHA256) {
			return nil, fmt.Errorf("cloud file changed; rescan before previewing")
		}
		refs[i].FileName = f.FileName
	}
	kind, size := "1", 350
	if large {
		kind, size = "2", 1920
	}
	var reply struct {
		URLs []originalLink `json:"urlList"`
	}
	err = c.postJSON(ctx, c.endpoints.DownloadURL, map[string]any{"fileList": refs, "type": kind, "thumbType": "imgszexqu", "thumbWidth": size, "thumbHeight": size}, &reply)
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, u := range reply.URLs {
		if _, ok := files[u.UniqueID]; !ok || links[u.UniqueID] != "" {
			return nil, fmt.Errorf("mismatched preview link")
		}
		links[u.UniqueID] = u.URL
	}
	result := make([]Preview, len(refs))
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
				result[i].JPEG, result[i].Err = c.previewJPEG(ctx, url, large)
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
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, fmt.Errorf("interrupted or oversized preview")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(cfg.Width)*int64(cfg.Height) > 16000000 {
		return nil, fmt.Errorf("invalid JPEG preview")
	}
	if _, err = jpeg.Decode(bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("incomplete JPEG preview")
	}
	return data, nil
}
