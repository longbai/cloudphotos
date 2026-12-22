package source

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// NewDir returns a source reading a local directory in place.
func NewDir(root string) (Source, error) {
	d := &dirBackend{root: root}
	return &offline{key: "dir:" + root, be: d, rangeOK: true}, nil
}

type dirBackend struct{ root string }

// ValidRel reports whether rel is a clean, relative, slash-separated path without "..".
func ValidRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0) {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func (d *dirBackend) entries(ctx context.Context) ([]entry, []string, error) {
	var out []entry
	var warns []string
	err := filepath.WalkDir(d.root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			warns = append(warns, fmt.Sprintf("skip %s: %v", p, err))
			if de != nil && de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == d.root {
			return nil
		}
		name := de.Name()
		if de.IsDir() {
			if strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(d.root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if de.Type()&fs.ModeSymlink != 0 {
			if MediaType(rel) != "" {
				warns = append(warns, fmt.Sprintf("skip symlink %s", rel))
			}
			return nil
		}
		if !de.Type().IsRegular() || strings.HasPrefix(name, ".") {
			return nil
		}
		fi, err := de.Info()
		if err != nil {
			warns = append(warns, fmt.Sprintf("skip %s: %v", rel, err))
			return nil
		}
		out = append(out, entry{
			rel: rel, size: fi.Size(), locator: rel,
			version: fmt.Sprintf("%d-%d", fi.Size(), fi.ModTime().UnixNano()),
		})
		return nil
	})
	return out, warns, err
}

// noSymlinkPath checks that every component of rel below root exists and is not a symlink.
func noSymlinkPath(root, rel string) (string, error) {
	if !ValidRel(rel) {
		return "", fmt.Errorf("invalid path %q", rel)
	}
	cur := root
	for _, seg := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s: symlinks are not followed", rel)
		}
	}
	return cur, nil
}

func (d *dirBackend) open(ctx context.Context, locator string, offset int64) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full, err := noSymlinkPath(d.root, locator)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%s: %w", locator, ErrNotFound)
		}
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%s: not a regular file", locator)
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, nil
}

func (d *dirBackend) readIndex() ([]byte, error) {
	p := filepath.Join(d.root, IndexFileName)
	fi, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path.Base(p))
	}
	if fi.Size() > 256<<20 {
		return nil, fmt.Errorf("index file too large")
	}
	return os.ReadFile(p)
}
