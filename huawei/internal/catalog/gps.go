package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/model"
	"github.com/longbai/cloudphotos/huawei/internal/source"
)

type position struct {
	lat, lon    *float64
	exif        *model.EXIF
	checkedEXIF bool
}

func gpsKey(a *model.Asset) string {
	r := a.Primary()
	if r == nil {
		return ""
	}
	// Recheck older misses after support for HEIF iloc and video loci.
	// Already located assets reuse their stored coordinates.
	prefix := "gps1:"
	switch strings.ToLower(path.Ext(r.Name)) {
	case ".heic", ".heif", ".mp4", ".mov", ".m4v", ".3gp":
		prefix = "gps2:"
	}
	if r.SHA256 != "" {
		return prefix + r.SHA256
	}
	if r.Version != "" {
		return prefix + a.ID + "\x00" + r.Version
	}
	return ""
}

func (c *Catalog) positions() (map[string]position, error) {
	rows, err := c.DB.Query("SELECT key,latitude,longitude,data FROM gps_cache LEFT JOIN photo_exif USING(key)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := map[string]position{}
	for rows.Next() {
		var key string
		var x, y sql.NullFloat64
		var data sql.NullString
		if err := rows.Scan(&key, &x, &y, &data); err != nil {
			return nil, err
		}
		p := position{lat: ptrFloat(x), lon: ptrFloat(y), checkedEXIF: data.Valid}
		if data.Valid {
			if err := json.Unmarshal([]byte(data.String), &p.exif); err != nil {
				return nil, err
			}
		}
		cache[key] = p
	}
	return cache, rows.Err()
}

func applyGPS(a *model.Asset, p position) {
	a.EXIF = p.exif
	if !source.ValidGPS(a.Latitude, a.Longitude) {
		a.Latitude, a.Longitude = p.lat, p.lon
	}
	if source.ValidGPS(a.Latitude, a.Longitude) {
		if name := gps2city.Address(*a.Latitude, *a.Longitude); name != "" && !slices.Contains(a.Places, name) {
			a.Places = append(a.Places, name)
		}
	}
}

// Save each completed probe and the matching active asset in one transaction.
// A cached NULL pair means no GPS was detected, never a failed network request.
func (c *Catalog) saveGPS(scan int64, a *model.Asset, key string, book *gps2city.Book) error {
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
	if key != "" {
		if a.Type == model.TypePhoto {
			// JSON null distinguishes a checked image without tags from a legacy GPS-only entry.
			data, err := json.Marshal(a.EXIF)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT OR REPLACE INTO photo_exif(key,data) VALUES(?,?)", key, string(data)); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO gps_cache(key,latitude,longitude) VALUES(?,?,?)", key, nullFloat(a.Latitude), nullFloat(a.Longitude)); err != nil {
			return err
		}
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

func (c *Catalog) FillGPS(ctx context.Context, src *source.CloudClient, workers int, progress func(int, int)) (GPSResult, error) {
	return c.FillGPSWithBook(ctx, src, workers, progress, nil, "", "", false)
}
func (c *Catalog) FillGPSWithBook(ctx context.Context, src source.MetadataSource, workers int, progress func(int, int), book *gps2city.Book, from, before string, onlyMovies bool) (GPSResult, error) {
	var res GPSResult
	snap, err := c.loadBase("")
	if err != nil {
		return res, err
	}
	if snap == nil {
		return res, apperr.Usagef("run scan before filling GPS")
	}
	cache, err := c.positions()
	if err != nil {
		return res, err
	}
	// Group identical content before network work. Only this goroutine writes SQLite.
	var pending [][]*model.Asset
	groups := map[string]int{}
	save := func(a *model.Asset, p position, hit bool) error {
		had := source.ValidGPS(a.Latitude, a.Longitude)
		oldPlaces := len(a.Places)
		applyGPS(a, p)
		if source.ValidGPS(a.Latitude, a.Longitude) {
			res.Located++
		}
		if !hit || (!had && a.Latitude != nil) || oldPlaces != len(a.Places) {
			if err := c.saveGPS(snap.Scan.ID, a, gpsKey(a), book); err != nil {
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
		key := gpsKey(a)
		p, hit := cache[key]
		if p.checkedEXIF || (a.Type != model.TypePhoto && (hit || source.ValidGPS(a.Latitude, a.Longitude))) {
			if err := save(a, p, hit); err != nil {
				return res, err
			}
			if key != "" {
				p.lat, p.lon = a.Latitude, a.Longitude
				cache[key] = p
			}
			continue
		}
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
				if err := save(a, position{lat: x.Lat, lon: x.Lon, exif: x.EXIF, checkedEXIF: true}, false); err != nil {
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
func (c *Catalog) SyncCloud(ctx context.Context, src *source.CloudClient, progress func(int)) (*ScanResult, error) {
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
			v, err := src.Revision(ctx)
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
