package exporter

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestCatalog(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "A #B")
	opts := Options{Catalog: true, Sidecar: "json", Update: true}
	for range 2 {
		if err := Run(root, path, dest, photos.Filter{}, opts, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{}
	verify := func() error {
		return Catalog(dest, true, func(r Record) error {
			if r.UUID != "AA" || len(r.SHA256) != 64 {
				t.Error(r)
			}
			files[r.Path] = r.Status
			return nil
		})
	}
	if err := verify(); err != nil || len(files) != 2 || files["a,b.jpg"] != "ok" {
		t.Fatal(err, files)
	}
	if err := os.WriteFile(filepath.Join(dest, "a,b.jpg"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dest, "a,b.jpg.json")); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil || files["a,b.jpg"] != "changed" || files["a,b.jpg.json"] != "missing" {
		t.Fatal(err, files)
	}
}
