package photos

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/longbai/cloudphotos/apple2/dbfile"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func openDatabase(path string) (*sql.DB, error) {
	return dbfile.Open(path, false)
}

type DatabaseVersion struct {
	UUID     string `json:"uuid"`
	Metadata int    `json:"metadata_version"`
	Table    string `json:"asset_table"`
}

func Version(path string) (DatabaseVersion, error) {
	var v DatabaseVersion
	db, err := openDatabase(path)
	if err != nil {
		return v, err
	}
	defer db.Close()
	err = db.QueryRow("SELECT Z_UUID,Z_VERSION,(SELECT name FROM sqlite_master WHERE type='table' AND name IN ('ZASSET','ZGENERICASSET') LIMIT 1) FROM Z_METADATA LIMIT 1").Scan(&v.UUID, &v.Metadata, &v.Table)
	return v, err
}

type Change struct {
	UUID   string `json:"uuid"`
	Status string `json:"status"`
}

func Compare(left, right string) ([]Change, error) {
	return CompareBy(left, right, func(a Asset) (string, error) { return a.UUID, nil })
}

// CompareBy matches unique identities and rejects ambiguous signatures.
func CompareBy(left, right string, key func(Asset) (string, error)) ([]Change, error) {
	seen := map[string][32]byte{}
	result := []Change{}
	for i, p := range []string{left, right} {
		root, path, err := Resolve(p)
		if err != nil {
			return nil, err
		}
		matched := map[string]bool{}
		err = Walk(root, path, Filter{}, func(a Asset) error {
			id, err := key(a)
			if err != nil {
				return err
			}
			if id == "" || matched[id] {
				return fmt.Errorf("empty or ambiguous signature %q", id)
			}
			matched[id] = true
			a.UUID = id
			a.Added = time.Time{}
			a.PreviewPath = ""
			a.AAEPath = ""
			a.Path, a.RawPath, a.LivePath, a.EditedPath = "", "", "", ""
			a.EditedLivePath = ""
			a.Missing = false
			data, err := json.Marshal(a)
			if err != nil {
				return err
			}
			hash := sha256.Sum256(data)
			if i == 0 {
				seen[a.UUID] = hash
				return nil
			}
			if old, ok := seen[a.UUID]; !ok {
				result = append(result, Change{a.UUID, "added"})
			} else if old != hash {
				result = append(result, Change{a.UUID, "changed"})
			}
			delete(seen, a.UUID)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for id := range seen {
		result = append(result, Change{id, "removed"})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].UUID < result[j].UUID })
	return result, nil
}

// Account for hidden and trashed records before identifying candidates.
func Orphans(root, path string) ([]string, error) {
	db, err := openDatabase(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var table string
	if err = db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name IN ('ZASSET','ZGENERICASSET') LIMIT 1").Scan(&table); err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT ZDIRECTORY,ZFILENAME FROM " + table + " WHERE ZFILENAME IS NOT NULL AND ZDIRECTORY IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var dir, name string
		if err := rows.Scan(&dir, &name); err != nil {
			return nil, err
		}
		known[filepath.Join(dir, strings.TrimSuffix(name, filepath.Ext(name)))] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	base := filepath.Join(root, "originals")
	files := []string{}
	err = filepath.WalkDir(base, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			return nil
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		stem := strings.TrimSuffix(rel, filepath.Ext(rel))
		if !known[stem] && !known[strings.TrimSuffix(stem, "_3")] && !known[strings.TrimSuffix(stem, "_4")] {
			files = append(files, p)
		}
		return nil
	})
	return files, err
}

// CheckDatabase checks filesystem access and SQLite schema readability without
// enumerating any assets or changing the database.
func CheckDatabase(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	db, err := openDatabase(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var supported bool
	if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name IN ('ZASSET','ZGENERICASSET','RKVersion'))").Scan(&supported); err != nil {
		return err
	}
	if !supported {
		return fmt.Errorf("unrecognized Photos database")
	}
	return nil
}
