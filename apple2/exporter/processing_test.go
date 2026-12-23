package exporter

import (
	"bytes"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestExportPreservesBytesAndReports(t *testing.T) {
	root, db, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(root, "originals/A/a.jpeg")
	original := []byte("opaque media bytes\x00\xff")
	if err := os.WriteFile(origin, original, 0600); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	report := filepath.Join(t.TempDir(), "report.csv")
	options := Options{Processing: Processing{Report: report, Touch: true}}
	if err := Run(root, db, dest, photos.Filter{Favorite: true}, options, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "a,b.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, original) {
		t.Fatal("export changed original bytes")
	}
	b, err := os.ReadFile(report)
	if err != nil || bytes.Count(b, []byte("exported")) != 1 {
		t.Fatal(err, string(b))
	}
}
func TestCleanupAndHardlink(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	opts := Options{Catalog: true, Processing: Processing{Hardlink: true}}
	if err := Run(root, path, dest, photos.Filter{}, opts, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	src, err := os.Stat(filepath.Join(root, "originals/A/a.jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.Stat(filepath.Join(dest, "a,b.jpg"))
	if err != nil || !os.SameFile(src, dst) {
		t.Fatal(err)
	}
	other := filepath.Join(dest, "untracked")
	if err := os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	opts.Cleanup = true
	if err := Run(root, path, dest, photos.Filter{UUID: []string{"not-matched"}}, opts, io.Discard, io.Discard); err == nil {
		t.Fatal("expected filtered cleanup to be rejected")
	}
	if _, err := os.Stat(filepath.Join(dest, "a,b.jpg")); err != nil {
		t.Fatal("filtered cleanup removed exported file:", err)
	}
	// Mark the exported file stale via a full unfiltered run after removing the asset from the fixture library.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DELETE FROM ZASSET")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		opts.Dry = dry
		if err := Run(root, path, dest, photos.Filter{}, opts, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(other); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dest, "a,b.jpg")); os.IsNotExist(err) == dry {
			t.Fatal("cleanup mismatch", dry, err)
		}
	}
}

func TestRetryHistory(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	opts := Options{Catalog: true}
	if err := Run(root, path, dest, photos.Filter{}, opts, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	calls := 0
	opts.Retry = 1
	opts.UpdateErrors = true
	opts.Download = func(id, kind, dir string) (string, error) {
		calls++
		if calls == 1 {
			return "", os.ErrDeadlineExceeded
		}
		p := filepath.Join(dir, "download.mov")
		return p, os.WriteFile(p, []byte("video"), 0600)
	}
	if err := Run(root, path, dest, photos.Filter{}, opts, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	if err := History(dest, true, func(e Event) error { t.Error(e); return nil }); err != nil {
		t.Fatal(err)
	}
}
