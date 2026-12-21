package exporter

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/longbai/cloudphotos/apple/testlib"
)

func TestConversion(t *testing.T) {
	root, db, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(root, "originals/A/a.jpeg")
	f, err := os.Create(origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 640, 320))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	dest := t.TempDir()
	report := filepath.Join(t.TempDir(), "report.csv")
	options := Options{Processing: Processing{JPEG: true, Thumbnail: true, Report: report, Touch: true, Quality: 85}}
	if err := Run(root, db, dest, photos.Filter{Favorite: true}, options, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "a,b_thumbnail.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 320 || cfg.Height != 160 {
		t.Fatal(err, cfg)
	}
	b, err := os.ReadFile(report)
	if err != nil || bytes.Count(b, []byte("exported")) != 2 {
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
	for _, dry := range []bool{true, false} {
		opts.Dry = dry
		if err := Run(root, path, dest, photos.Filter{UUID: []string{"not-matched"}}, opts, io.Discard, io.Discard); err != nil {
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
