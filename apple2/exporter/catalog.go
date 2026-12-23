package exporter

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/longbai/cloudphotos/apple2/dbfile"
	"os"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	_ "modernc.org/sqlite"
)

const catalogName = ".applephotos-export.sqlite"

type Record struct {
	Path   string `json:"path"`
	UUID   string `json:"uuid"`
	Kind   string `json:"resource"`
	SHA256 string `json:"sha256"`
	Status string `json:"status,omitempty"`
}

func catalog(dir string, create bool) (*sql.DB, error) {
	path := filepath.Join(dir, catalogName)
	st, err := os.Lstat(path)
	if err == nil && !st.Mode().IsRegular() {
		return nil, errors.New("export catalog must be a regular file")
	}
	if err != nil && (!create || !os.IsNotExist(err)) {
		return nil, err
	}
	db, err := dbfile.Open(path, create)
	if err != nil {
		return nil, err
	}
	if create {
		_, err = db.Exec(`CREATE TABLE IF NOT EXISTS applephotos_files(path TEXT PRIMARY KEY,uuid TEXT NOT NULL, resource TEXT NOT NULL, sha256 TEXT NOT NULL)`)
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

func record(db *sql.DB, root *os.Root, rel string, a photos.Asset, sidecar string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	files := map[string]string{rel: a.Resource}
	if sidecar != "" {
		files[rel+"."+sidecar] = "sidecar"
	}
	for path, kind := range files {
		sum, err := digest(root, path)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT OR REPLACE INTO applephotos_files(path,uuid,resource,sha256) VALUES (?,?,?,?)", path, a.UUID, kind, hex.EncodeToString(sum))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func Catalog(dir string, verify bool, visit func(Record) error) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	db, err := catalog(dir, false)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query("SELECT path,uuid,resource,sha256 FROM applephotos_files ORDER BY path")
	if err != nil {
		return err
	}
	defer rows.Close()
	failures := 0
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.Path, &r.UUID, &r.Kind, &r.SHA256); err != nil {
			return err
		}
		if !filepath.IsLocal(r.Path) {
			return fmt.Errorf("unsafe catalog path %q", r.Path)
		}
		if verify {
			st, err := root.Lstat(r.Path)
			switch {
			case os.IsNotExist(err):
				r.Status = "missing"
			case err != nil:
				return err
			case !st.Mode().IsRegular():
				r.Status = "not-regular"
			default:
				sum, err := digest(root, r.Path)
				if err != nil {
					return err
				}
				r.Status = "ok"
				if !strings.EqualFold(hex.EncodeToString(sum), r.SHA256) {
					r.Status = "changed"
				}
			}
			if r.Status != "ok" {
				failures++
			}
		}
		if err := visit(r); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if failures > 0 {
		return apperr.New(apperr.Mismatch, "%d files failed verification", failures)
	}
	return nil
}
