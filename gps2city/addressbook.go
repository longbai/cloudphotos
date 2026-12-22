package gps2city

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const earthKM = 6371.0088
const deg = math.Pi / 180

// DistanceKM returns the great-circle distance in kilometres.
func DistanceKM(lat, lon, x, y float64) float64 {
	h := math.Pow(math.Sin((lat-x)*deg/2), 2) + math.Cos(x*deg)*math.Cos(lat*deg)*math.Pow(math.Sin((lon-y)*deg/2), 2)
	return 2 * earthKM * math.Asin(math.Sqrt(min(1, h)))
}

// Place represents a named WGS84 point with a match radius in metres.
type Place struct {
	Country string  `json:"country,omitempty"`
	ZH      string  `json:"name_zh"`
	EN      string  `json:"name_en"`
	Lat     float64 `json:"latitude"`
	Lon     float64 `json:"longitude"`
	Radius  float64 `json:"radius_m"`
}

const schema = `
CREATE TABLE IF NOT EXISTS address_meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
INSERT OR REPLACE INTO address_meta VALUES('revision',hex(randomblob(16)));
CREATE TABLE IF NOT EXISTS address_points(
 id INTEGER PRIMARY KEY, country TEXT NOT NULL, name_zh TEXT NOT NULL, name_en TEXT NOT NULL,
 latitude REAL NOT NULL, longitude REAL NOT NULL, radius_m REAL NOT NULL,
 UNIQUE(country,name_zh,name_en,latitude,longitude));
CREATE TABLE IF NOT EXISTS address_names(name TEXT NOT NULL, point_id INTEGER NOT NULL,
 PRIMARY KEY(name,point_id)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS address_names_by_point ON address_names(point_id);
CREATE VIRTUAL TABLE IF NOT EXISTS address_bounds USING rtree(id,x0,x1,y0,y1,z0,z1);`

func connect(path, mode string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(path)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	db, err := sql.Open("sqlite", u.String()+"?mode="+mode+"&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func valid(lat, lon float64) bool { return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 }

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// Cartesian bounds avoid special cases at the poles and the antimeridian.
func xyz(lat, lon float64) (float64, float64, float64) {
	s, c := math.Sincos(lat * deg)
	return c * math.Cos(lon*deg), c * math.Sin(lon*deg), s
}

// ImportCSV merges UTF-8 named points into a dedicated SQLite database atomically.
func ImportCSV(path string, r io.Reader) (int, error) {
	reader := csv.NewReader(r)
	header, err := reader.Read()
	if err != nil {
		return 0, fmt.Errorf("address CSV header: %w", err)
	}
	cols := map[string]int{}
	for i, h := range header {
		k := normalize(strings.TrimPrefix(h, "\ufeff"))
		switch k {
		case "lat":
			k = "latitude"
		case "lng", "lon":
			k = "longitude"
		case "name", "address":
			k = "name_zh"
		}
		if _, ok := cols[k]; ok {
			return 0, fmt.Errorf("duplicate column %q", k)
		}
		cols[k] = i
	}
	for _, k := range []string{"latitude", "longitude"} {
		if _, ok := cols[k]; !ok {
			return 0, fmt.Errorf("missing column %s", k)
		}
	}
	return importPoints(path, func() (Place, []string, error) {
		row, err := reader.Read()

		if err != nil {
			return Place{}, nil, err
		}
		get := func(k string) string {
			if i, ok := cols[k]; ok {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		zh, en := get("name_zh"), get("name_en")
		lat, e1 := strconv.ParseFloat(get("latitude"), 64)
		lon, e2 := strconv.ParseFloat(get("longitude"), 64)
		radius := 500.0
		if v := get("radius_m"); v != "" {
			radius, err = strconv.ParseFloat(v, 64)
		}
		if (zh == "" && en == "") || !utf8.ValidString(zh+en+get("aliases")) || e1 != nil || e2 != nil || !valid(lat, lon) || err != nil || !(radius > 0 && radius <= 100000) {
			return Place{}, nil, fmt.Errorf("expected UTF-8 name, WGS84 coordinates and radius_m in (0,100000]")
		}
		return Place{ZH: zh, EN: en, Lat: lat, Lon: lon, Radius: radius, Country: strings.ToUpper(get("country"))}, strings.Split(get("aliases"), "|"), nil
	})
}

type nextPoint func() (Place, []string, error)

func importPoints(path string, next nextPoint) (int, error) {
	if _, err := os.Stat(path); err == nil {
		return writePoints(path, next)
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".addresses-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	if err = f.Close(); err != nil {
		return 0, err
	}
	n, err := writePoints(f.Name(), next)
	if err != nil {
		return 0, err
	}
	return n, os.Link(f.Name(), path)
}

func writePoints(path string, next nextPoint) (int, error) {
	db, err := connect(path, "rw")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var unrelated bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master) AND NOT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='address_points')`).Scan(&unrelated); err != nil {
		return 0, err
	}
	if unrelated {
		return 0, fmt.Errorf("refusing to import into an unrelated SQLite database")
	}
	if _, err = tx.Exec(schema); err != nil {
		return 0, err
	}
	upsert, err := tx.Prepare(`INSERT INTO address_points(country,name_zh,name_en,latitude,longitude,radius_m) VALUES(?,?,?,?,?,?)
 ON CONFLICT(country,name_zh,name_en,latitude,longitude) DO UPDATE SET radius_m=excluded.radius_m RETURNING id`)
	if err != nil {
		return 0, err
	}
	defer upsert.Close()
	n := 0
	for {
		p, aliases, err := next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("address record %d: %w", n+1, err)
		}
		zh, en, lat, lon, radius := p.ZH, p.EN, p.Lat, p.Lon, p.Radius
		var id int64
		if err = upsert.QueryRow(p.Country, zh, en, lat, lon, radius).Scan(&id); err != nil {
			return 0, err
		}
		if _, err = tx.Exec("DELETE FROM address_names WHERE point_id=?", id); err != nil {
			return 0, err
		}
		for _, name := range append([]string{zh, en}, aliases...) {
			if key := normalize(name); key != "" {
				if _, err = tx.Exec("INSERT OR IGNORE INTO address_names VALUES(?,?)", key, id); err != nil {
					return 0, err
				}
			}
		}
		x, y, z := xyz(lat, lon)
		d := radius / (1000 * earthKM)
		if _, err = tx.Exec("INSERT OR REPLACE INTO address_bounds VALUES(?,?,?,?,?,?,?)", id, x-d, x+d, y-d, y+d, z-d, z+d); err != nil {
			return 0, err
		}
		n++
	}
	if n == 0 {
		return 0, fmt.Errorf("empty address CSV")
	}
	return n, tx.Commit()
}

// Book is a read-only gazetteer. Close it when the scan finishes.
type Book struct {
	Revision string
	db       *sql.DB
	tx       *sql.Tx
	near     *sql.Stmt
}

const fields = "p.country,p.name_zh,p.name_en,p.latitude,p.longitude,p.radius_m"

// Open opens a read-only snapshot. Reopen after another process imports data.
func Open(path string) (*Book, error) {
	db, err := connect(path, "ro")
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		return nil, err
	}
	stmt, err := tx.Prepare("SELECT " + fields + ` FROM address_bounds b JOIN address_points p ON p.id=b.id
 WHERE b.x0<=?1 AND b.x1>=?1 AND b.y0<=?2 AND b.y1>=?2 AND b.z0<=?3 AND b.z1>=?3 ORDER BY p.id`)
	if err != nil {
		tx.Rollback()
		db.Close()
		return nil, err
	}
	book := &Book{db: db, tx: tx, near: stmt}
	if err = tx.QueryRow("SELECT value FROM address_meta WHERE key='revision'").Scan(&book.Revision); err != nil {
		book.Close()
		return nil, err
	}
	return book, nil
}

// Close releases the SQLite snapshot.
func (b *Book) Close() { b.near.Close(); b.tx.Rollback(); b.db.Close() }

func readPlaces(rows *sql.Rows) ([]Place, error) {
	defer rows.Close()
	var out []Place
	for rows.Next() {
		var p Place
		if err := rows.Scan(&p.Country, &p.ZH, &p.EN, &p.Lat, &p.Lon, &p.Radius); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Lookup returns all matching names and aliases in insertion order.
func (b *Book) Lookup(name string) ([]Place, error) {
	rows, err := b.tx.Query("SELECT "+fields+" FROM address_names n JOIN address_points p ON p.id=n.point_id WHERE n.name=? ORDER BY p.id", normalize(name))
	if err != nil {
		return nil, err
	}
	return readPlaces(rows)
}

// Reverse finds the closest point within its radius, returning nil, nil on a miss.
func (b *Book) Reverse(lat, lon float64) (*Place, error) {
	if !valid(lat, lon) {
		return nil, fmt.Errorf("invalid coordinates")
	}
	x, y, z := xyz(lat, lon)
	rows, err := b.near.Query(x, y, z)
	if err != nil {
		return nil, err
	}
	matches, err := readPlaces(rows)
	if err != nil {
		return nil, err
	}
	var best *Place
	dist := math.Inf(1)
	for _, p := range matches {
		d := DistanceKM(lat, lon, p.Lat, p.Lon) * 1000
		if d <= p.Radius && d < dist {
			best = &p
			dist = d
		}
	}
	return best, nil
}
