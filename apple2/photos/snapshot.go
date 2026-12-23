package photos

import (
	"fmt"
	"github.com/longbai/cloudphotos/apple2/dbfile"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Snapshot uses SQLite's transactionally consistent online copy, including WAL data.
func Snapshot(library, dest string) error {
	_, path, err := Resolve(library)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(dest), ".snapshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	temp, err := filepath.Abs(filepath.Join(dir, "Photos.sqlite"))
	if err != nil {
		return err
	}
	db, err := dbfile.OpenSnapshotSource(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO ?", temp); err != nil {
		return err
	}
	return os.Link(temp, dest)
}

// Match is one matching value in a regular SQLite table.
type Match struct{ Table, Column, Value string }

func Grep(library string, re *regexp.Regexp, visit func(Match) error) error {
	_, path, err := Resolve(library)
	if err != nil {
		return err
	}
	db, err := openDatabase(path)
	if err != nil {
		return err
	}
	defer db.Close()
	tables, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return err
	}
	defer tables.Close()
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			return err
		}
		rows, err := db.Query(fmt.Sprintf(`SELECT * FROM "%s"`, strings.ReplaceAll(name, `"`, `""`)))
		if err != nil {
			return err
		}
		err = func() error {
			defer rows.Close()
			cols, err := rows.Columns()
			if err != nil {
				return err
			}
			data := make([]any, len(cols))
			ptr := make([]any, len(cols))
			for i := range data {
				ptr[i] = &data[i]
			}
			for rows.Next() {
				if err := rows.Scan(ptr...); err != nil {
					return err
				}
				for i, v := range data {
					if s, ok := v.(string); ok && re.MatchString(s) {
						if err := visit(Match{name, cols[i], s}); err != nil {
							return err
						}
					}
				}
			}
			return rows.Err()
		}()
		if err != nil {
			return err
		}
	}
	return tables.Err()
}
