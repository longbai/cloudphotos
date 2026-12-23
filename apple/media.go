package apple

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

func (g *gallery) lookupRecord(ctx context.Context, id, kind string) (ckRecord, error) {
	var resp ckQueryResp
	err := g.ckRecords(ctx, "lookup", map[string]any{
		"zoneID":  map[string]string{"zoneName": "PrimarySync"},
		"records": []map[string]string{{"recordName": id}},
	}, &resp)
	if err != nil {
		return ckRecord{}, err
	}
	for _, r := range resp.Records {
		if r.RecordName == id && r.RecordType == kind {
			return r, nil
		}
	}
	return ckRecord{}, source.ErrNotFound
}

func (g *gallery) originalURL(ctx context.Context, id string) (string, error) {
	asset, err := g.lookupRecord(ctx, id, "CPLAsset")
	if err != nil {
		return "", err
	}
	if ref := asset.masterID(); ref != "" {
		master, err := g.lookupRecord(ctx, ref, "CPLMaster")
		if err != nil {
			return "", err
		}
		if res, ok := master.resource("resOriginalRes"); ok {
			return res.DownloadURL, nil
		}
	}
	if res, ok := asset.resource("resOriginalRes"); ok {
		return res.DownloadURL, nil
	}
	return "", source.ErrNotFound
}

const maxPreviewBytes = 16 << 20

func (g *gallery) thumbnailURL(ctx context.Context, id string) (string, error) {
	asset, err := g.lookupRecord(ctx, id, "CPLAsset")
	if err != nil {
		return "", err
	}
	if res, ok := asset.resource("resJPEGThumbRes"); ok && res.Size <= maxPreviewBytes {
		return res.DownloadURL, nil
	}
	if ref := asset.masterID(); ref != "" {
		master, err := g.lookupRecord(ctx, ref, "CPLMaster")
		if err != nil {
			return "", err
		}
		if res, ok := master.resource("resJPEGThumbRes"); ok && res.Size <= maxPreviewBytes {
			return res.DownloadURL, nil
		}
	}
	return "", errors.New("iCloud thumbnail unavailable")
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
	original, err := g.originalURL(ctx, r.Locator)
	if err != nil {
		return nil, err
	}
	end := r.Size
	if end < 0 {
		if offset > 0 {
			return nil, errors.New("iCloud range download requires known original size")
		}
		end = 1<<62 - 1
	}
	return g.openURL(ctx, original, r.Size, offset, end)
}

func (g *gallery) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	return source.ReadBatch(ctx, rs, workers, func(ctx context.Context, _ int, r model.Resource) source.MetadataReading {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if r.Size <= 0 {
			return source.MetadataReading{Err: errors.New("unknown iCloud media size")}
		}
		original, err := g.originalURL(ctx, r.Locator)
		if err != nil {
			return source.MetadataReading{Err: err}
		}
		return source.ReadMetadata(r, func(start, n int64) ([]byte, error) {
			rc, err := g.openURL(ctx, original, r.Size, start, start+n)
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

// Previews uses the cloud thumbnail for both preview sizes.
func (g *gallery) Previews(ctx context.Context, rs []model.Resource, _ bool) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, len(rs))
	for i, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := g.preview(ctx, r)
		if apperr.Code(err) == apperr.Login {
			return nil, err
		}
		out[i].Data, out[i].Err = data, err
	}
	return out, nil
}

func (g *gallery) preview(ctx context.Context, r model.Resource) ([]byte, error) {
	if g.key == "" || r.SourceKey != g.key || r.Locator == "" {
		return nil, errors.New("invalid iCloud resource")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target, err := g.thumbnailURL(ctx, r.Locator)
	if err != nil {
		return nil, err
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
	return cloud.ReadJPEG(resp.Body, maxPreviewBytes, 32e6)
}
