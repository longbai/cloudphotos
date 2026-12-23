// Package manifest keeps the per-destination export ledger used for incremental
// export and offline verification.
package manifest

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Dir is the hidden directory inside an export destination.
const Dir = ".cloudphotos"

// Output kinds and states.
const (
	KindMedia   = "media"
	KindSidecar = "sidecar"

	StatusPending    = "pending"
	StatusCommitted  = "committed"
	StatusSuperseded = "superseded"
)

const schema = `
CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS runs(
  id INTEGER PRIMARY KEY, started_at TEXT NOT NULL, finished_at TEXT, mode TEXT NOT NULL, profile TEXT,
  template_key TEXT, status TEXT NOT NULL, written INTEGER DEFAULT 0, skipped INTEGER DEFAULT 0, failed INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS outputs(
  id INTEGER PRIMARY KEY, asset_id TEXT NOT NULL, role TEXT NOT NULL, kind TEXT NOT NULL,
  rel_path TEXT NOT NULL, path_key TEXT NOT NULL UNIQUE, template_key TEXT NOT NULL,
  version TEXT, size INTEGER, sha256 TEXT, mtime_ns INTEGER, status TEXT NOT NULL,
  needs_recheck INTEGER NOT NULL DEFAULT 0, tmp_path TEXT, run_id INTEGER, updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS outputs_asset ON outputs(asset_id, role, kind);
CREATE TABLE IF NOT EXISTS failures(
  id INTEGER PRIMARY KEY, run_id INTEGER NOT NULL, asset_id TEXT NOT NULL, role TEXT NOT NULL, kind TEXT NOT NULL,
  error_code TEXT NOT NULL, message TEXT, at TEXT NOT NULL, resolved INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS failures_asset ON failures(asset_id, role, kind, resolved);
`

// ErrNoManifest means the destination has no export ledger.
var ErrNoManifest = errors.New("no export manifest")

// Manifest is an open export ledger.
type Manifest struct {
	DB   *sql.DB
	Dest string
}

// Path returns the manifest database path for dest.
func Path(dest string) string { return filepath.Join(dest, Dir, "manifest.sqlite") }

// Exists reports whether dest has a manifest.
func Exists(dest string) bool {
	fi, err := os.Lstat(Path(dest))
	return err == nil && fi.Mode().IsRegular()
}

// Open opens the manifest. With create it is created if absent; with readOnly nothing is written.
func Open(dest string, create, readOnly bool) (*Manifest, error) {
	p := Path(dest)
	if !Exists(dest) {
		if !create {
			return nil, ErrNoManifest
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return nil, err
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	dsn := u.String() + "?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)"
	if readOnly {
		dsn = u.String() + "?mode=ro&_pragma=busy_timeout(10000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if !readOnly {
		if _, err := db.Exec(schema); err != nil {
			db.Close()
			return nil, fmt.Errorf("init manifest: %w", err)
		}
		_ = os.Chmod(p, 0o600)
	} else if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Manifest{DB: db, Dest: dest}, nil
}

// Close closes the database.
func (m *Manifest) Close() error { return m.DB.Close() }

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// Meta returns a meta value ("" if unset).
func (m *Manifest) Meta(key string) string {
	var v string
	_ = m.DB.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&v)
	return v
}

// SetMeta sets a meta value.
func (m *Manifest) SetMeta(key, value string) error {
	_, err := m.DB.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// Output is one managed file inside the destination.
type Output struct {
	ID           int64
	AssetID      string
	Role         string
	Kind         string
	RelPath      string
	PathKey      string
	TemplateKey  string
	Version      string
	Size         int64
	SHA256       string
	MtimeNs      int64
	Status       string
	NeedsRecheck bool
	TmpPath      string
}

// Outputs returns every row, oldest first.
func (m *Manifest) Outputs() ([]Output, error) {
	rows, err := m.DB.Query(`SELECT id,asset_id,role,kind,rel_path,path_key,template_key,version,size,sha256,mtime_ns,status,needs_recheck,tmp_path
		FROM outputs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Output
	for rows.Next() {
		var o Output
		var ver, sha, tmp sql.NullString
		var size, mt sql.NullInt64
		var rc int
		if err := rows.Scan(&o.ID, &o.AssetID, &o.Role, &o.Kind, &o.RelPath, &o.PathKey, &o.TemplateKey,
			&ver, &size, &sha, &mt, &o.Status, &rc, &tmp); err != nil {
			return nil, err
		}
		o.Version, o.SHA256, o.TmpPath = ver.String, sha.String, tmp.String
		o.Size, o.MtimeNs = size.Int64, mt.Int64
		if !size.Valid {
			o.Size = -1
		}
		o.NeedsRecheck = rc != 0
		out = append(out, o)
	}
	return out, rows.Err()
}

// BeginRun records the start of an export run.
func (m *Manifest) BeginRun(mode, profile, templateKey string) (int64, error) {
	res, err := m.DB.Exec(`INSERT INTO runs(started_at, mode, profile, template_key, status) VALUES(?,?,?,?,?)`,
		now(), mode, profile, templateKey, "running")
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishRun records run totals.
func (m *Manifest) FinishRun(id int64, status string, written, skipped, failed int) error {
	_, err := m.DB.Exec(`UPDATE runs SET finished_at=?, status=?, written=?, skipped=?, failed=? WHERE id=?`,
		now(), status, written, skipped, failed, id)
	return err
}

// InsertPending reserves a path for a new output before it is committed.
func (m *Manifest) InsertPending(runID int64, o *Output) error {
	res, err := m.DB.Exec(`INSERT INTO outputs(asset_id,role,kind,rel_path,path_key,template_key,version,size,sha256,status,tmp_path,run_id,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, o.AssetID, o.Role, o.Kind, o.RelPath, o.PathKey, o.TemplateKey,
		o.Version, o.Size, o.SHA256, StatusPending, o.TmpPath, runID, now())
	if err != nil {
		return err
	}
	o.ID, err = res.LastInsertId()
	o.Status = StatusPending
	return err
}

// MarkPending turns an existing row back into a pending rewrite of the same path.
func (m *Manifest) MarkPending(runID int64, o *Output) error {
	_, err := m.DB.Exec(`UPDATE outputs SET version=?, size=?, sha256=?, status=?, tmp_path=?, run_id=?, template_key=?, updated_at=? WHERE id=?`,
		o.Version, o.Size, o.SHA256, StatusPending, o.TmpPath, runID, o.TemplateKey, now(), o.ID)
	o.Status = StatusPending
	return err
}

// Commit marks an output as durably written.
func (m *Manifest) Commit(id int64, size int64, sha string, mtimeNs int64) error {
	_, err := m.DB.Exec(`UPDATE outputs SET status=?, size=?, sha256=?, mtime_ns=?, tmp_path=NULL, needs_recheck=0, updated_at=? WHERE id=?`,
		StatusCommitted, size, sha, mtimeNs, now(), id)
	return err
}

// Touch updates the recorded modification time and clears the recheck flag after a successful content check.
func (m *Manifest) Touch(id int64, mtimeNs int64) error {
	_, err := m.DB.Exec(`UPDATE outputs SET mtime_ns=?, needs_recheck=0, updated_at=? WHERE id=?`, mtimeNs, now(), id)
	return err
}

// Supersede retires a row; its file stays on disk and its path stays reserved.
func (m *Manifest) Supersede(id int64) error {
	_, err := m.DB.Exec(`UPDATE outputs SET status=?, updated_at=? WHERE id=?`, StatusSuperseded, now(), id)
	return err
}

// Delete removes a pending row whose file was never committed.
func (m *Manifest) Delete(id int64) error {
	_, err := m.DB.Exec(`DELETE FROM outputs WHERE id=? AND status=?`, id, StatusPending)
	return err
}

// SetRecheck flags outputs that verify found missing or corrupted.
func (m *Manifest) SetRecheck(id int64) error {
	_, err := m.DB.Exec(`UPDATE outputs SET needs_recheck=1 WHERE id=?`, id)
	return err
}

// RecordFailure stores a per-item failure.
func (m *Manifest) RecordFailure(runID int64, assetID, role, kind, code, msg string) error {
	_, err := m.DB.Exec(`INSERT INTO failures(run_id,asset_id,role,kind,error_code,message,at) VALUES(?,?,?,?,?,?,?)`,
		runID, assetID, role, kind, code, msg, now())
	return err
}

// ResolveFailures marks earlier failures of an item resolved.
func (m *Manifest) ResolveFailures(assetID, role, kind string) error {
	_, err := m.DB.Exec(`UPDATE failures SET resolved=1 WHERE asset_id=? AND role=? AND kind=? AND resolved=0`, assetID, role, kind)
	return err
}

// OutputKey identifies an output in both the export plan and the failure ledger.
func OutputKey(assetID, role, kind string) string { return assetID + "\x00" + role + "\x00" + kind }

// UnresolvedFailures returns the set of items whose latest attempt failed.
func (m *Manifest) UnresolvedFailures() (map[string]bool, error) {
	rows, err := m.DB.Query(`SELECT DISTINCT asset_id, role, kind FROM failures WHERE resolved=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var a, r, k string
		if err := rows.Scan(&a, &r, &k); err != nil {
			return nil, err
		}
		out[OutputKey(a, r, k)] = true
	}
	return out, rows.Err()
}
