package catalog

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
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
func (c *Catalog) saveGPS(scan int64, a *model.Asset, book *gps2city.Book) error {
	tx, err := c.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE assets SET latitude=?,longitude=?,places=? WHERE scan_id=? AND id=?", nullFloat(a.Latitude), nullFloat(a.Longitude), nullList(a.Places), scan, a.ID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return fmt.Errorf("catalog changed during GPS scan")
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

type GPSResult struct {
	Checked   int `json:"checked"`
	Located   int `json:"located"`
	Addressed int `json:"addressed"`
	Failed    int `json:"failed"`
}

const gpsBatchSize = 48

func (c *Catalog) FillGPS(ctx context.Context, src source.MetadataSource, workers int, progress func(int, int)) (GPSResult, error) {
	return c.FillGPSWithBook(ctx, src, workers, progress, nil, "", "", false)
}
func (c *Catalog) FillGPSWithBook(ctx context.Context, src source.MetadataSource, workers int, progress func(int, int), book *gps2city.Book, from, before string, onlyMovies bool) (GPSResult, error) {
	var res GPSResult
	snap, err := c.LoadAddress("")
	if err != nil {
		return res, err
	}
	if snap == nil {
		return res, apperr.Usagef("run scan before filling GPS")
	}
	// Group identical content before network work. Only this goroutine writes SQLite.
	var pending [][]*model.Asset
	groups := map[string]int{}
	save := func(a *model.Asset, p mediaMetadata, hit bool) error {
		had := source.ValidGPS(a.Latitude, a.Longitude)
		oldPlaces := len(a.Places)
		applyMetadata(a, p)
		if source.ValidGPS(a.Latitude, a.Longitude) {
			res.Located++
		}
		if !hit || (!had && a.Latitude != nil) || oldPlaces != len(a.Places) {
			if err := c.saveGPS(snap.Scan.ID, a, book); err != nil {
				return err
			}
		}
		if len(a.Places) > 0 || a.AddressZH != "" || a.AddressEN != "" {
			res.Addressed++
		}
		return nil
	}
	for i := range snap.Assets {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		a := &snap.Assets[i]
		if a.Missing || a.Primary() == nil || (onlyMovies && a.Type != model.TypeVideo) || a.TakenLocal < from || (before != "" && a.TakenLocal >= before) {
			continue
		}
		if !a.EXIFPending && !a.GPSPending {
			if err := save(a, mediaMetadata{}, true); err != nil {
				return res, err
			}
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
	for start := 0; start < len(pending); start += gpsBatchSize {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		batch := pending[start:min(start+gpsBatchSize, len(pending))]
		rs := make([]model.Resource, len(batch))
		for i, group := range batch {
			rs[i] = *group[0].Primary()
		}
		readings := src.GPSBatch(ctx, rs, workers)
		for i, x := range readings {
			if x.Err != nil {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				if apperr.Code(x.Err) == apperr.Login {
					return res, x.Err
				}
				if first == nil {
					first = x.Err
				}
				res.Failed++
				consecutive++
				if consecutive >= 5 {
					return res, apperr.New(apperr.Partial, "GPS paused after five consecutive failures: %v", x.Err)
				}
				continue
			}
			consecutive = 0
			res.Checked++
			for _, a := range batch[i] {
				if err := save(a, mediaMetadata{lat: x.Lat, lon: x.Lon, exif: x.EXIF}, false); err != nil {
					return res, err
				}
			}
		}
		if progress != nil {
			progress(start+len(batch), len(pending))
		}
	}
	if first != nil {
		return res, apperr.New(apperr.Partial, "%d GPS reads failed, resume with scan --gps-only: %v", res.Failed, first)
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
