package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/gallery/transfer"
)

// ScanResult summarizes a completed scan.
type ScanResult struct {
	ScanID   int64
	Assets   int
	Added    int
	Albums   int
	Missing  int
	Hashed   int
	Warnings []string
}

// Scan enumerates src page by page into a staging area and publishes it when complete.
// On failure the previous snapshot stays active and an exit-code-4 error is returned.
func (c *Catalog) Scan(ctx context.Context, src source.Source, digest bool, progress func(n int)) (*ScanResult, error) {
	lock, err := transfer.AcquireLock(c.Dir)
	if err != nil {
		return nil, fmt.Errorf("another scan is running on profile %q", c.Profile)
	}
	defer lock.Release()
	caps, err := src.Capabilities(ctx)
	if err != nil {
		return nil, apperr.Wrap(apperr.Partial, fmt.Errorf("scan: %w", err))
	}
	prev, err := c.Digests()
	if err != nil {
		return nil, err
	}
	_, isCloud := src.(source.MetadataSource)
	var previous map[string]mediaMetadata
	if isCloud {
		previous, err = c.previousMetadata()
		if err != nil {
			return nil, err
		}
	}
	id, err := c.BeginScan(caps)
	if err != nil {
		return nil, err
	}
	res := &ScanResult{ScanID: id}
	fail := func(err error) (*ScanResult, error) {
		_ = c.FailScan(id, err.Error())
		if code := apperr.Code(err); code == apperr.Login || code == apperr.Usage {
			return nil, err
		}
		return nil, apperr.Wrap(apperr.Partial, fmt.Errorf("scan incomplete, previous snapshot kept: %w", err))
	}
	albums, err := src.ListAlbums(ctx)
	if err != nil {
		return fail(err)
	}
	if err := c.WriteAlbums(id, albums); err != nil {
		return fail(err)
	}
	res.Albums = len(albums)
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		assets, next, err := src.ListAssets(ctx, cursor)
		if err != nil {
			return fail(err)
		}
		for i := range assets {
			for j := range assets[i].Resources {
				r := &assets[i].Resources[j]
				if r.SHA256 != "" {
					continue
				}
				if d, ok := prev[assets[i].ID+"\x00"+r.Role]; ok && r.Version != "" && d.Version == r.Version {
					r.SHA256 = d.SHA256
					continue
				}
				if digest {
					sum, err := hashResource(ctx, src, r)
					if err != nil {
						res.Warnings = append(res.Warnings, fmt.Sprintf("digest %s: %v", r.Name, err))
						continue
					}
					r.SHA256 = sum
					res.Hashed++
				}
			}
			if isCloud {
				p, hit := previous[metadataKey(&assets[i])]
				assets[i].GPSFromListing = source.ValidGPS(assets[i].Latitude, assets[i].Longitude)
				// A removed server location must not reappear from the old listing.
				if p.fromListing && !assets[i].GPSFromListing {
					p, hit = mediaMetadata{}, false
				}
				assets[i].EXIFPending = assets[i].Type == model.TypePhoto && !hit
				assets[i].GPSPending = !hit && !source.ValidGPS(assets[i].Latitude, assets[i].Longitude)
				applyMetadata(&assets[i], p)
			} else {
				applyMetadata(&assets[i], mediaMetadata{})
			}
		}
		if err := c.WritePage(id, assets, next); err != nil {
			return fail(err)
		}
		res.Assets += len(assets)
		if progress != nil {
			progress(res.Assets)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if err := c.DB.QueryRow(`SELECT count(*) FROM assets n WHERE n.scan_id=? AND NOT EXISTS
 (SELECT 1 FROM assets p WHERE p.scan_id=CAST((SELECT value FROM meta WHERE key='active_scan') AS INTEGER) AND p.id=n.id AND p.missing=0)`, id).Scan(&res.Added); err != nil {
		return fail(err)
	}
	missing, err := c.Publish(id)
	if err != nil {
		return fail(err)
	}
	if cloud, ok := src.(source.RevisionClient); ok {
		if v := cloud.ListedRevision(); v != "" {
			if err := c.setMeta("cloud_revision", fmt.Sprintf("%d:%s", id, v)); err != nil {
				return nil, err
			}
		}
	}
	res.Missing = missing
	res.Warnings = append(src.Warnings(), res.Warnings...)
	return res, nil
}

func hashResource(ctx context.Context, src source.Source, r *model.Resource) (string, error) {
	rc, err := src.OpenStream(ctx, *r, 0)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
