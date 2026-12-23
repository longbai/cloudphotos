package apple

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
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
	req := cloud.Request{Client: g.media, Label: "iCloud media", URL: raw, Trusted: trustedHost, Header: http.Header{"Accept-Encoding": {"identity"}}}
	return req.Open(ctx, size, start, end)
}

func (g *gallery) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	if g.key == "" || r.SourceKey != g.key || r.Role != model.RoleOriginal || r.Locator == "" {
		return nil, errors.New("invalid iCloud resource")
	}
	if offset < 0 || (r.Size >= 0 && offset > r.Size) {
		return nil, errors.New("invalid iCloud offset")
	}
	if r.Size >= 0 && offset == r.Size {
		return http.NoBody, nil
	}
	original, err := g.originalURL(ctx, r.Locator)
	if err != nil {
		return nil, err
	}
	return g.openURL(ctx, original, r.Size, offset, r.Size)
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
		return source.ReadStreamMetadata(r, func(start, end int64) (io.ReadCloser, error) { return g.openURL(ctx, original, r.Size, start, end) })
	})
}

// Previews uses the cloud thumbnail for both preview sizes.
func (g *gallery) Previews(ctx context.Context, rs []model.Resource, _ bool) ([]cloud.Preview, error) {
	return source.PreviewBatch(ctx, rs, func(r model.Resource) ([]byte, error) { return g.preview(ctx, r) })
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
	req := cloud.Request{Client: g.media, Label: "iCloud preview", URL: target, Trusted: trustedHost}
	return req.JPEG(ctx, maxPreviewBytes)
}
