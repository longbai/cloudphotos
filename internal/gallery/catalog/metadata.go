package catalog

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/gallery/transfer"
)

type mediaMetadata struct {
	fromListing bool
	lat, lon    *float64
	exif        *model.EXIF
}

func metadataKey(a *model.Asset) string {
	r := a.Primary()
	if r == nil {
		return ""
	}
	if r.SHA256 != "" {
		return "sha256:" + r.SHA256
	}
	if r.Version != "" {
		return "version:" + a.ID + "\x00" + r.Version
	}
	return ""
}

func applyMetadata(a *model.Asset, p mediaMetadata) {
	if p.exif != nil {
		a.EXIF = p.exif
		// Use the original capture time when the listing supplies none, and backfill missing timezone offset.
		if a.TakenLocal == "" && p.exif.DateTimeOriginal != "" {
			if _, err := time.Parse("2006-01-02T15:04:05", p.exif.DateTimeOriginal); err == nil {
				a.TakenLocal, a.TakenOffset = p.exif.DateTimeOriginal, p.exif.OffsetTimeOriginal
			}
		} else if a.TakenOffset == "" && p.exif.OffsetTimeOriginal != "" && a.TakenLocal == p.exif.DateTimeOriginal {
			a.TakenOffset = p.exif.OffsetTimeOriginal
		}
	}
	if !source.ValidGPS(a.Latitude, a.Longitude) {
		a.Latitude, a.Longitude = p.lat, p.lon
	}
	if source.ValidGPS(a.Latitude, a.Longitude) {
		if name := gps2city.Address(*a.Latitude, *a.Longitude); name != "" && !slices.Contains(a.Places, name) {
			a.Places = append(a.Places, name)
		}
	}
}

// Save coordinates, addresses and camera fields atomically.
func (c *Catalog) saveReading(scan int64, a *model.Asset, book *gps2city.Book) error {
	tx, err := c.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE assets SET taken_local=?,taken_offset=?,latitude=?,longitude=?,places=? WHERE scan_id=? AND id=?", emptyNull(a.TakenLocal), emptyNull(a.TakenOffset), nullFloat(a.Latitude), nullFloat(a.Longitude), nullList(a.Places), scan, a.ID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("catalog changed during metadata indexing")
	}
	if book != nil && source.ValidGPS(a.Latitude, a.Longitude) {
		p, err := storeAddress(tx, book, *a.Latitude, *a.Longitude)
		if err != nil {
			return err
		}
		a.AddressZH, a.AddressEN = p.ZH, p.EN
	}
	if err := saveMetadata(tx, scan, a); err != nil {
		return err
	}
	return tx.Commit()
}

type MetadataResult struct {
	Checked   int `json:"checked"`
	Located   int `json:"located"`
	Addressed int `json:"addressed"`
	Failed    int `json:"failed"`
}

const metadataBatchSize = 48

func (c *Catalog) IndexMetadata(ctx context.Context, src source.MetadataSource, workers int, progress func(int, int), book *gps2city.Book) (MetadataResult, error) {
	var res MetadataResult
	// Do not let an automatic refresh replace the snapshot being filled.
	lock, err := transfer.AcquireLock(c.Dir)
	if err != nil {
		return res, fmt.Errorf("another scan is running on profile %q", c.Profile)
	}
	defer lock.Release()
	snap, err := c.LoadActive()
	if err != nil {
		return res, err
	}
	if snap == nil {
		return res, apperr.Usagef("missing catalog snapshot")
	}
	// Group identical content before network work. Only this goroutine writes SQLite.
	var pending [][]*model.Asset
	groups := map[string]int{}
	count := func(a *model.Asset) {
		if source.ValidGPS(a.Latitude, a.Longitude) {
			res.Located++
		}
		if len(a.Places) > 0 || a.AddressZH != "" || a.AddressEN != "" {
			res.Addressed++
		}
	}
	for i := range snap.Assets {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		a := &snap.Assets[i]
		if a.Missing || a.Primary() == nil {
			continue
		}
		if !a.MetadataPending {
			count(a)
			continue
		}
		key := metadataKey(a)
		if j, ok := groups[key]; ok {
			pending[j] = append(pending[j], a)
			continue
		}
		if key != "" {
			groups[key] = len(pending)
		}
		pending = append(pending, []*model.Asset{a})
	}
	var first error
	consecutive := 0
	if progress != nil {
		progress(0, len(pending))
	}
	for start := 0; start < len(pending); start += metadataBatchSize {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		batch := pending[start:min(start+metadataBatchSize, len(pending))]
		rs := make([]model.Resource, len(batch))
		for i, group := range batch {
			rs[i] = *group[0].Primary()
		}
		readings := src.ReadMetadataBatch(ctx, rs, workers)
		if len(readings) != len(batch) {
			return res, apperr.New(apperr.Partial, "incomplete metadata batch")
		}
		// A parallel batch can contain successful reads after a failure. Save
		// those before stopping so the next scan does not fetch them again.
		var pause error
		for i, x := range readings {
			if x.Err != nil {
				if ctx.Err() != nil {
					pause = ctx.Err()
					continue
				}
				if apperr.Code(x.Err) == apperr.Login {
					pause = x.Err
					continue
				}
				if first == nil {
					first = x.Err
				}
				res.Failed++
				consecutive++
				if consecutive >= 5 && pause == nil {
					pause = apperr.New(apperr.Partial, "metadata indexing paused after five consecutive failures: %v", x.Err)
				}
				continue
			}
			consecutive = 0
			res.Checked++
			for _, a := range batch[i] {
				applyMetadata(a, mediaMetadata{lat: x.Lat, lon: x.Lon, exif: x.EXIF})
				count(a)
				if err := c.saveReading(snap.Scan.ID, a, book); err != nil {
					return res, err
				}
			}
		}
		if pause != nil {
			return res, pause
		}
		if progress != nil {
			progress(start+len(batch), len(pending))
		}
	}
	if first != nil {
		return res, apperr.New(apperr.Partial, "%d metadata reads failed: %v", res.Failed, first)
	}
	return res, nil
}

// SyncCloud skips listing only when a trusted revision belongs to the active
// snapshot. When it changes, enumerate both lists to catch backdated imports.
func (c *Catalog) SyncCloud(ctx context.Context, src source.IndexedClient, progress func(int)) (*ScanResult, error) {
	rev, ok := src.(source.RevisionClient)
	if !ok {
		return c.Scan(ctx, src, false, progress)
	}
	act, err := c.Active()
	if err != nil {
		return nil, err
	}
	if act != nil {
		old, err := c.meta("cloud_revision")
		if err != nil {
			return nil, err
		}
		if old != "" {
			v, err := rev.Revision(ctx)
			if err != nil {
				return nil, err
			}
			if v != "" && old == strconv.FormatInt(act.ID, 10)+":"+v {
				return &ScanResult{ScanID: act.ID, Assets: act.Items, Missing: act.Missing}, nil
			}
		}
	}
	return c.Scan(ctx, src, false, progress)
}

// HasPendingMetadata avoids loading the whole library for an up-to-date query.
func (c *Catalog) HasPendingMetadata(ctx context.Context) (bool, error) {
	var pending bool
	err := c.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assets
 WHERE scan_id=CAST((SELECT value FROM meta WHERE key='active_scan') AS INTEGER)
 AND missing=0 AND metadata_key IS NULL)`).Scan(&pending)
	return pending, err
}
