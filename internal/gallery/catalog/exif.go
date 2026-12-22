package catalog

import (
	"database/sql"
	"strings"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// A non-NULL metadata_key marks a completed probe, including a photo without
// any EXIF tags. Only an unchanged resource can reuse the fields on rescan.
const metadataColumns = `metadata_key TEXT, camera_make TEXT, camera_model TEXT, lens_make TEXT, lens_model TEXT,
 iso INTEGER, focal_length_mm REAL, focal_length_35mm INTEGER, digital_zoom_ratio REAL,
 aperture REAL, exposure_seconds REAL, date_time_original TEXT, offset_time_original TEXT, gps_from_listing INTEGER`

// Keep all fields on the asset row. Existing catalogs need only the additive
// columns, with no provider-specific paths or data conversion.
func ensureMetadataColumns(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT name FROM pragma_table_info('assets')")
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, column := range strings.Split(metadataColumns, ",") {
		if existing[strings.Fields(column)[0]] {
			continue
		}
		if _, err := tx.Exec("ALTER TABLE assets ADD COLUMN " + column); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const readTags = `coalesce(camera_make,''),coalesce(camera_model,''),coalesce(lens_make,''),coalesce(lens_model,''),
 coalesce(iso,0),coalesce(focal_length_mm,0),coalesce(focal_length_35mm,0),coalesce(digital_zoom_ratio,0),
 coalesce(aperture,0),coalesce(exposure_seconds,0),coalesce(date_time_original,''),coalesce(offset_time_original,'')`

func tagDest(x *model.EXIF) []any {
	return []any{&x.Make, &x.Model, &x.LensMake, &x.LensModel, &x.ISO, &x.FocalLength, &x.FocalLength35mm, &x.DigitalZoomRatio, &x.FNumber, &x.ExposureTime, &x.DateTimeOriginal, &x.OffsetTimeOriginal}
}

func saveMetadata(tx *sql.Tx, scan int64, a *model.Asset) error {
	var x model.EXIF
	if a.EXIF != nil {
		x = *a.EXIF
	}
	_, err := tx.Exec(`UPDATE assets SET metadata_key=?,camera_make=?,camera_model=?,lens_make=?,lens_model=?,
 iso=NULLIF(?,0),focal_length_mm=NULLIF(?,0),focal_length_35mm=NULLIF(?,0),digital_zoom_ratio=NULLIF(?,0),
 aperture=NULLIF(?,0),exposure_seconds=NULLIF(?,0),date_time_original=?,offset_time_original=?
 WHERE scan_id=? AND id=?`, metadataKey(a), emptyNull(x.Make), emptyNull(x.Model), emptyNull(x.LensMake), emptyNull(x.LensModel),
		x.ISO, x.FocalLength, x.FocalLength35mm, x.DigitalZoomRatio, x.FNumber, x.ExposureTime, emptyNull(x.DateTimeOriginal), emptyNull(x.OffsetTimeOriginal), scan, a.ID)
	return err
}

// Only a refresh needs the old snapshot's cache. Ordinary queries fetch
// the requested rows directly, without loading the entire library.
func (c *Catalog) previousMetadata() (map[string]mediaMetadata, error) {
	rows, err := c.DB.Query(`SELECT metadata_key,latitude,longitude,coalesce(gps_from_listing,latitude IS NOT NULL),` + readTags + ` FROM assets
 WHERE scan_id=CAST((SELECT value FROM meta WHERE key='active_scan') AS INTEGER)
 AND metadata_key IS NOT NULL AND metadata_key!=''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := map[string]mediaMetadata{}
	for rows.Next() {
		var key string
		var x model.EXIF
		var p mediaMetadata
		if err := rows.Scan(append([]any{&key, &p.lat, &p.lon, &p.fromListing}, tagDest(&x)...)...); err != nil {
			return nil, err
		}
		if x != (model.EXIF{}) {
			p.exif = &x
		}
		cache[key] = p
	}
	return cache, rows.Err()
}
