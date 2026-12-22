package catalog

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/longbai/cloudphotos/gps2city"
)

const addressSchema = `
CREATE TABLE IF NOT EXISTS photo_addresses(
 latitude REAL NOT NULL, longitude REAL NOT NULL,
 address_zh TEXT NOT NULL, address_en TEXT NOT NULL COLLATE NOCASE,
 country_zh TEXT NOT NULL, country_en TEXT NOT NULL COLLATE NOCASE,
 PRIMARY KEY(latitude,longitude)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS address_zh_idx ON photo_addresses(address_zh);
CREATE INDEX IF NOT EXISTS address_en_idx ON photo_addresses(address_en);
CREATE INDEX IF NOT EXISTS country_zh_idx ON photo_addresses(country_zh);
CREATE INDEX IF NOT EXISTS country_en_idx ON photo_addresses(country_en);
CREATE INDEX IF NOT EXISTS asset_gps_idx ON assets(scan_id,latitude,longitude);
`

func storeAddress(tx *sql.Tx, book *gps2city.Book, lat, lon float64) (*gps2city.Place, error) {
	p, err := book.Reverse(lat, lon)
	if err != nil {
		return nil, err
	}
	if p == nil {
		p = &gps2city.Place{}
	}
	zh, en := p.Countries()
	_, err = tx.Exec("INSERT OR REPLACE INTO photo_addresses VALUES(?,?,?,?,?,?)", lat, lon, p.ZH, p.EN, zh, en)
	return p, err
}

// IndexAddresses also caches misses. A new gazetteer revision invalidates
// previous matches in the same transaction as the replacement.
func (c *Catalog) IndexAddresses(ctx context.Context, book *gps2city.Book) (int, error) {
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var changed bool
	if err = tx.QueryRow("SELECT NOT EXISTS (SELECT 1 FROM meta WHERE key='address_revision' AND value=?)", book.Revision).Scan(&changed); err != nil {
		return 0, err
	}
	if changed {
		if _, err = tx.Exec("DELETE FROM photo_addresses"); err != nil {
			return 0, err
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO meta VALUES('address_revision',?)", book.Revision); err != nil {
			return 0, err
		}
	}
	rows, err := tx.Query(`SELECT DISTINCT latitude,longitude FROM assets a
 WHERE scan_id=CAST((SELECT value FROM meta WHERE key='active_scan') AS INTEGER)
 AND latitude IS NOT NULL AND longitude IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM photo_addresses p WHERE p.latitude=a.latitude AND p.longitude=a.longitude)`)
	if err != nil {
		return 0, err
	}
	var pending [][2]float64
	for rows.Next() {
		var xy [2]float64
		if err = rows.Scan(&xy[0], &xy[1]); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, xy)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for _, xy := range pending {
		if err = ctx.Err(); err != nil {
			return 0, err
		}
		if _, err = storeAddress(tx, book, xy[0], xy[1]); err != nil {
			return 0, fmt.Errorf("reverse geocode: %w", err)
		}
	}
	return len(pending), tx.Commit()
}
