package exporter

import (
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/apple2/photos"
)

type journal struct {
	db       *sql.DB
	run      string
	file     *os.File
	writer   *csv.Writer
	progress io.Writer
	count    int
}

func (o Options) start(log io.Writer) (*journal, error) {
	j := &journal{}
	if o.Progress {
		j.progress = log
	}
	if o.Report != "" && !o.Dry {
		f, err := os.OpenFile(o.Report, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		j.file = f
		j.writer = csv.NewWriter(f)
		if err := j.writer.Write([]string{"uuid", "resource", "status", "destination", "error"}); err != nil {
			f.Close()
			return nil, err
		}
		j.writer.Flush()
		if err := j.writer.Error(); err != nil {
			f.Close()
			return nil, err
		}
	}
	return j, nil
}
func (j *journal) write(a photos.Asset, status, path string, problem error) error {
	j.count++
	if j.progress != nil {
		fmt.Fprintf(j.progress, "[%d] %s %s %s\n", j.count, a.UUID, a.Resource, status)
	}

	msg := ""
	if problem != nil {
		msg = problem.Error()
	}
	if err := j.insert(a, status, path, msg); err != nil {
		return err
	}
	if j.writer == nil {
		return nil
	}
	if err := j.writer.Write([]string{a.UUID, a.Resource, status, path, msg}); err != nil {
		return err
	}
	j.writer.Flush()
	return j.writer.Error()
}

// Cleanup never traverses arbitrary files. It removes only previously cataloged
// regular files whose checksums still match, after a successful complete scan.
func cleanup(library, dir string, keep map[string]bool, dry bool, log io.Writer) error {
	root, err := os.OpenRoot(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	var stale []Record
	err = Catalog(dir, false, func(r Record) error {
		if !keep[r.Path] && !strings.HasPrefix(filepath.Base(r.Path), catalogName) {
			stale = append(stale, r)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var db *sql.DB
	if !dry {
		db, err = catalog(dir, true)
		if err != nil {
			return err
		}
		defer db.Close()
	}
	for _, r := range stale {
		if _, err := destination(library, filepath.Dir(filepath.Join(dir, r.Path))); err != nil {
			return err
		}
		st, err := root.Lstat(r.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			continue
		}
		sum, err := digest(root, r.Path)
		if err != nil {
			return err
		}
		if hex.EncodeToString(sum) != r.SHA256 {
			fmt.Fprintln(log, "keep changed:", r.Path)
			continue
		}
		fmt.Fprintln(log, "cleanup:", r.Path)
		if !dry {
			if err := root.Remove(r.Path); err != nil {
				return err
			}
			if _, err = db.Exec("DELETE FROM applephotos_files WHERE path=?", r.Path); err != nil {
				return err
			}
		}
	}
	return nil
}
