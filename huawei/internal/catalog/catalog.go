// Package catalog stores per-profile library snapshots in SQLite.
package catalog

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/model"
	"github.com/longbai/cloudphotos/internal/storage"
	_ "modernc.org/sqlite" // pure Go driver
)

// Source kinds a profile can be bound to.
const (
	KindOffline = "offline"
	KindCloud   = "cloud"
)

// Scan states.
const (
	ScanRunning   = "running"
	ScanPublished = "published"
	ScanFailed    = "failed"
)

const schema = `
CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS gps_cache(
  key TEXT PRIMARY KEY, latitude REAL, longitude REAL);
CREATE TABLE IF NOT EXISTS photo_exif(
  key TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS local_edits(
  asset_id TEXT PRIMARY KEY, version TEXT NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sources(
  path TEXT PRIMARY KEY, added_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS scans(
  id INTEGER PRIMARY KEY, started_at TEXT NOT NULL, finished_at TEXT, status TEXT NOT NULL,
  cursor TEXT, items INTEGER NOT NULL DEFAULT 0, missing INTEGER NOT NULL DEFAULT 0,
  caps TEXT, error TEXT);
CREATE TABLE IF NOT EXISTS assets(
  scan_id INTEGER NOT NULL REFERENCES scans(id) ON DELETE CASCADE, id TEXT NOT NULL,
  name TEXT NOT NULL, type TEXT NOT NULL, taken_local TEXT, taken_offset TEXT,
  latitude REAL, longitude REAL,
  favorite INTEGER, edited INTEGER, live INTEGER, screenshot INTEGER, has_raw INTEGER,
  title TEXT, description TEXT, keywords TEXT, persons TEXT, places TEXT, labels TEXT,
  missing INTEGER NOT NULL DEFAULT 0, source_key TEXT NOT NULL,
  PRIMARY KEY(scan_id, id));
CREATE TABLE IF NOT EXISTS albums(
  scan_id INTEGER NOT NULL REFERENCES scans(id) ON DELETE CASCADE, id TEXT NOT NULL, name TEXT NOT NULL,
  PRIMARY KEY(scan_id, id));
CREATE TABLE IF NOT EXISTS asset_albums(
  scan_id INTEGER NOT NULL REFERENCES scans(id) ON DELETE CASCADE, asset_id TEXT NOT NULL, album_id TEXT NOT NULL,
  PRIMARY KEY(scan_id, asset_id, album_id));
CREATE TABLE IF NOT EXISTS resources(
  scan_id INTEGER NOT NULL REFERENCES scans(id) ON DELETE CASCADE, asset_id TEXT NOT NULL, role TEXT NOT NULL,
  name TEXT NOT NULL, size INTEGER, sha256 TEXT, quality TEXT NOT NULL, version TEXT,
  source_key TEXT NOT NULL, locator TEXT NOT NULL,
  PRIMARY KEY(scan_id, asset_id, role));
`

const schemaVersion = "1"

// ErrNoProfile means the profile has never been initialized by a scan.
var ErrNoProfile = errors.New("profile has no catalog")

// Catalog is an open profile catalog.
type Catalog struct {
	DB      *sql.DB
	Profile string
	Dir     string
}

// ListProfiles returns the names of initialized profiles.
func ListProfiles(configDir string) ([]string, error) {
	var out []string
	add := func(profile string) error {
		_, err := os.Stat(filepath.Join(storage.ProfileDir(configDir, profile), "catalog.sqlite"))
		if os.IsNotExist(err) {
			return nil
		}
		if err == nil {
			out = append(out, profile)
		}
		return err
	}
	if err := add("default"); err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(filepath.Join(configDir, "profiles"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range ents {
		if e.IsDir() && e.Name() != "default" && storage.ValidProfile(e.Name()) {
			if err := add(e.Name()); err != nil {
				return nil, err
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// Open opens (and with create, initializes) a profile catalog.
func Open(configDir, profile string, create bool) (*Catalog, error) {
	if !storage.ValidProfile(profile) {
		return nil, apperr.Usagef("invalid profile name %q", profile)
	}
	dir := storage.ProfileDir(configDir, profile)
	p := filepath.Join(dir, "catalog.sqlite")
	if _, err := os.Stat(p); os.IsNotExist(err) {
		if !create {
			return nil, ErrNoProfile
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(p)}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init catalog: %w", err)
	}
	// Seamless column migration for earlier catalogs created before GPS columns existed.
	_, _ = db.Exec(`ALTER TABLE assets ADD COLUMN latitude REAL`)
	_, _ = db.Exec(`ALTER TABLE assets ADD COLUMN longitude REAL`)
	if _, err := db.Exec(addressSchema); err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(p, 0o600)
	c := &Catalog{DB: db, Profile: profile, Dir: dir}
	if v, _ := c.meta("schema_version"); v == "" {
		if err := c.setMeta("schema_version", schemaVersion); err != nil {
			db.Close()
			return nil, err
		}
	} else if v != schemaVersion {
		db.Close()
		return nil, fmt.Errorf("catalog schema version %s is not supported by this build", v)
	}
	return c, nil
}

// Close closes the database.
func (c *Catalog) Close() error { return c.DB.Close() }

func (c *Catalog) meta(key string) (string, error) {
	var v string
	err := c.DB.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (c *Catalog) setMeta(key, value string) error {
	_, err := c.DB.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// Binding describes which source a profile is bound to.
type Binding struct {
	SourceID string
	Kind     string
	Paths    []string
}

// Binding returns the profile binding, or nil if unbound.
func (c *Catalog) Binding() (*Binding, error) {
	id, err := c.meta("source_id")
	if err != nil || id == "" {
		return nil, err
	}
	kind, _ := c.meta("source_kind")
	b := &Binding{SourceID: id, Kind: kind}
	rows, err := c.DB.Query(`SELECT path FROM sources ORDER BY added_at, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		b.Paths = append(b.Paths, p)
	}
	return b, rows.Err()
}

// Bind binds an unbound profile, or adds offline paths to an existing offline binding.
func (c *Catalog) Bind(kind string, paths []string) (*Binding, error) {
	b, err := c.Binding()
	if err != nil {
		return nil, err
	}
	if b != nil && b.Kind != kind {
		return nil, apperr.Usagef("profile %q is bound to a %s source; use another --profile for a %s source", c.Profile, b.Kind, kind)
	}
	tx, err := c.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if b == nil {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return nil, err
		}
		for k, v := range map[string]string{"source_id": hex.EncodeToString(buf), "source_kind": kind} {
			if _, err := tx.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
				return nil, err
			}
		}
	}
	for _, p := range paths {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO sources(path, added_at) VALUES(?,?)`, p, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.Binding()
}

// ScanInfo describes one scan.
type ScanInfo struct {
	ID         int64
	StartedAt  string
	FinishedAt string
	Status     string
	Items      int
	Missing    int
	Caps       model.Capabilities
	Error      string
}

func (c *Catalog) scanBy(where string, args ...any) (*ScanInfo, error) {
	var s ScanInfo
	var fin, caps, errS sql.NullString
	err := c.DB.QueryRow(`SELECT id, started_at, finished_at, status, items, missing, caps, error FROM scans `+where, args...).
		Scan(&s.ID, &s.StartedAt, &fin, &s.Status, &s.Items, &s.Missing, &caps, &errS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.FinishedAt, s.Error = fin.String, errS.String
	if caps.Valid {
		_ = json.Unmarshal([]byte(caps.String), &s.Caps)
	}
	return &s, nil
}

// Active returns the currently published snapshot, or nil.
func (c *Catalog) Active() (*ScanInfo, error) {
	v, err := c.meta("active_scan")
	if err != nil || v == "" {
		return nil, err
	}
	id, _ := strconv.ParseInt(v, 10, 64)
	return c.scanBy(`WHERE id=?`, id)
}

// Latest returns the most recent scan of any status, or nil.
func (c *Catalog) Latest() (*ScanInfo, error) {
	return c.scanBy(`ORDER BY id DESC LIMIT 1`)
}

// BeginScan starts a new staging scan, discarding abandoned ones.
func (c *Catalog) BeginScan(caps model.Capabilities) (int64, error) {
	active, _ := c.meta("active_scan")
	if _, err := c.DB.Exec(`DELETE FROM scans WHERE status=? AND CAST(id AS TEXT)<>?`, ScanRunning, active); err != nil {
		return 0, err
	}
	cj, _ := json.Marshal(caps)
	res, err := c.DB.Exec(`INSERT INTO scans(started_at, status, caps) VALUES(?,?,?)`, now(), ScanRunning, string(cj))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// WriteAlbums stores the album list of a staging scan.
func (c *Catalog) WriteAlbums(scanID int64, albums []model.Album) error {
	tx, err := c.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range albums {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO albums(scan_id,id,name) VALUES(?,?,?)`, scanID, a.ID, a.Name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nullBool(b *bool) any {
	if b == nil {
		return nil
	}
	if *b {
		return 1
	}
	return 0
}

func nullStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func nullList(l []string) any {
	if l == nil {
		return nil
	}
	b, _ := json.Marshal(l)
	return string(b)
}

func emptyNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullFloat(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func insertAsset(tx *sql.Tx, scanID int64, a *model.Asset) error {
	missing := 0
	if a.Missing {
		missing = 1
	}
	_, err := tx.Exec(`INSERT OR REPLACE INTO assets(scan_id,id,name,type,taken_local,taken_offset,latitude,longitude,favorite,edited,live,screenshot,has_raw,
		title,description,keywords,persons,places,labels,missing,source_key) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		scanID, a.ID, a.Name, a.Type, emptyNull(a.TakenLocal), emptyNull(a.TakenOffset),
		nullFloat(a.Latitude), nullFloat(a.Longitude),
		nullBool(a.Favorite), nullBool(a.Edited), nullBool(a.Live), nullBool(a.Screenshot), nullBool(a.HasRaw),
		nullStr(a.Title), nullStr(a.Description), nullList(a.Keywords), nullList(a.Persons), nullList(a.Places), nullList(a.Labels),
		missing, a.SourceKey)
	if err != nil {
		return err
	}
	for _, al := range a.AlbumIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO asset_albums(scan_id,asset_id,album_id) VALUES(?,?,?)`, scanID, a.ID, al); err != nil {
			return err
		}
	}
	for _, r := range a.Resources {
		var size any
		if r.Size >= 0 {
			size = r.Size
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO resources(scan_id,asset_id,role,name,size,sha256,quality,version,source_key,locator)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, scanID, a.ID, r.Role, r.Name, size, emptyNull(r.SHA256), r.Quality,
			emptyNull(r.Version), r.SourceKey, r.Locator); err != nil {
			return err
		}
	}
	return nil
}

// WritePage stores one page of assets and the cursor that follows it, atomically.
func (c *Catalog) WritePage(scanID int64, assets []model.Asset, next string) error {
	tx, err := c.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i := range assets {
		if err := insertAsset(tx, scanID, &assets[i]); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE scans SET cursor=?, items=items+? WHERE id=?`, next, len(assets), scanID); err != nil {
		return err
	}
	return tx.Commit()
}

// FailScan marks a staging scan failed; the previous snapshot stays active.
func (c *Catalog) FailScan(scanID int64, msg string) error {
	tx, err := c.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range []string{"assets", "albums", "asset_albums", "resources"} {
		if _, err := tx.Exec(`DELETE FROM `+t+` WHERE scan_id=?`, scanID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE scans SET status=?, finished_at=?, error=? WHERE id=?`, ScanFailed, now(), msg, scanID); err != nil {
		return err
	}
	return tx.Commit()
}

// Publish atomically makes a completed staging scan the active snapshot.
// Assets of the previous snapshot that were not seen are carried over marked missing.
func (c *Catalog) Publish(scanID int64) (int, error) {
	tx, err := c.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var prev sql.NullInt64
	var v string
	if err := tx.QueryRow(`SELECT value FROM meta WHERE key='active_scan'`).Scan(&v); err == nil {
		n, _ := strconv.ParseInt(v, 10, 64)
		prev = sql.NullInt64{Int64: n, Valid: true}
	}
	missing := 0
	if prev.Valid {
		res, err := tx.Exec(`INSERT INTO assets(scan_id,id,name,type,taken_local,taken_offset,latitude,longitude,favorite,edited,live,screenshot,has_raw,
			title,description,keywords,persons,places,labels,missing,source_key)
			SELECT ?,id,name,type,taken_local,taken_offset,latitude,longitude,favorite,edited,live,screenshot,has_raw,
			title,description,keywords,persons,places,labels,1,source_key FROM assets p
			WHERE p.scan_id=? AND NOT EXISTS (SELECT 1 FROM assets n WHERE n.scan_id=? AND n.id=p.id)`,
			scanID, prev.Int64, scanID)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		missing = int(n)
		if _, err := tx.Exec(`INSERT OR IGNORE INTO asset_albums(scan_id,asset_id,album_id)
			SELECT ?, aa.asset_id, aa.album_id FROM asset_albums aa JOIN assets a ON a.scan_id=? AND a.id=aa.asset_id AND a.missing=1
			WHERE aa.scan_id=? AND EXISTS (SELECT 1 FROM albums al WHERE al.scan_id=? AND al.id=aa.album_id)`,
			scanID, scanID, prev.Int64, scanID); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(`UPDATE scans SET status=?, finished_at=?, cursor=NULL, missing=? WHERE id=?`, ScanPublished, now(), missing, scanID); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO meta(key,value) VALUES('active_scan',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, strconv.FormatInt(scanID, 10)); err != nil {
		return 0, err
	}
	// Drop data of older snapshots; keep scan rows as history.
	for _, t := range []string{"assets", "albums", "asset_albums", "resources"} {
		if _, err := tx.Exec(`DELETE FROM `+t+` WHERE scan_id<>?`, scanID); err != nil {
			return 0, err
		}
	}
	return missing, tx.Commit()
}

// Digest is a known content digest for a resource version.
type Digest struct{ Version, SHA256 string }

// Digests returns known digests of the active snapshot keyed by asset ID + "\x00" + role.
func (c *Catalog) Digests() (map[string]Digest, error) {
	out := map[string]Digest{}
	act, err := c.Active()
	if err != nil || act == nil {
		return out, err
	}
	rows, err := c.DB.Query(`SELECT asset_id, role, version, sha256 FROM resources WHERE scan_id=? AND sha256 IS NOT NULL AND version IS NOT NULL`, act.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, r, v, s string
		if err := rows.Scan(&a, &r, &v, &s); err != nil {
			return nil, err
		}
		out[a+"\x00"+r] = Digest{v, s}
	}
	return out, rows.Err()
}
