package source_test

import (
	"archive/zip"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
)

func TestDirSourceAndLivePairing(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "IMG_20250301_101500.jpg"), []byte("photo-a"))
	mustWrite(t, filepath.Join(root, "IMG_20250302_120000.jpg"), []byte("live-photo"))
	mustWrite(t, filepath.Join(root, "IMG_20250302_120000.mp4"), []byte("live-video"))
	mustWrite(t, filepath.Join(root, "undated.mp4"), []byte("video-c"))

	// Symlink pointing outside root must be skipped.
	outside := filepath.Join(t.TempDir(), "secret.jpg")
	mustWrite(t, outside, []byte("secret"))
	if err := os.Symlink(outside, filepath.Join(root, "escape.jpg")); err != nil {
		t.Fatal(err)
	}

	src, err := source.NewDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	ctx := context.Background()
	caps, err := src.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !caps.Live || caps.Albums || caps.Favorite {
		t.Fatalf("unexpected caps: %+v", caps)
	}

	assets, next, err := src.ListAssets(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if next != "" {
		t.Fatalf("expected single page, got cursor %q", next)
	}
	if len(assets) != 3 {
		t.Fatalf("expected 3 assets (photo, live pair, video), got %d", len(assets))
	}
	if len(src.Warnings()) == 0 {
		t.Fatalf("expected warning for skipped symlink")
	}

	byName := map[string]model.Asset{}
	for _, a := range assets {
		byName[a.Name] = a
	}
	live := byName["IMG_20250302_120000.jpg"]
	if live.Type != model.TypePhoto || live.Live == nil || !*live.Live || len(live.Resources) != 2 {
		t.Fatalf("expected paired live photo with 2 resources, got %+v", live)
	}
	if live.TakenLocal != "2025-03-02T12:00:00" {
		t.Fatalf("unexpected taken time: %q", live.TakenLocal)
	}
	if byName["undated.mp4"].TakenLocal != "" {
		t.Fatalf("expected undated.mp4 to have empty TakenLocal")
	}

	// Range read from offset 4
	rc, err := src.OpenStream(ctx, live.Resources[0], 4)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "-photo" {
		t.Fatalf("offset read got %q, want %q", got, "-photo")
	}
}

func TestZipSourceMaliciousEntriesRejected(t *testing.T) {
	zp := filepath.Join(t.TempDir(), "test.zip")
	f, err := os.Create(zp)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name string, mode fs.FileMode, body []byte) {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	add("good/IMG_20250101_000000.jpg", 0o644, []byte("ok-1"))
	add("good/IMG_20250101_000000.jpg", 0o644, []byte("ok-2")) // duplicate entry name
	add("../escape.jpg", 0o644, []byte("bad"))
	add("/abs.jpg", 0o644, []byte("bad"))
	add("link.jpg", fs.ModeSymlink|0o777, []byte("/etc/passwd"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	src, err := source.NewZip(zp)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	assets, _, err := src.ListAssets(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 2 {
		t.Fatalf("expected 2 valid assets (duplicate entries kept distinct), got %d", len(assets))
	}
	if len(src.Warnings()) < 3 {
		t.Fatalf("expected >=3 rejection warnings, got %v", src.Warnings())
	}
}

func mustWrite(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
