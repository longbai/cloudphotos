package exporter

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
)

func TestCloudResources(t *testing.T) {
	a := photos.Asset{Edited: true, Live: true, Missing: true}
	o := Options{Processing: Processing{AAE: true}}
	items := o.available(a, map[string]bool{"raw": true, "edited-live": true, "aae": true})
	if len(items) != 6 {
		t.Fatal(items)
	}
	o.SkipRaw = true
	o.SkipEdited = true
	if len(o.available(a, map[string]bool{"raw": true, "edited-live": true, "aae": true})) != 3 {
		t.Fatal("unexpected companion")
	}
}
func TestRealExif(t *testing.T) {
	if _, err := exec.LookPath("exiftool"); err != nil {
		t.Skip("needs exiftool")
	}
	path := filepath.Join(t.TempDir(), "photo.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 100, 80)), nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	opts := Options{ExifTool: true}
	err = opts.prepare(lib, photos.Asset{Title: "Export title", Path: path}, resource{"original", path}, func(_ *os.Root, copyPath string, _ photos.Asset) error {
		if copyPath == path {
			t.Fatal("expected a staged copy")
		}
		data, err := exec.Command("exiftool", "-s3", "-Title", copyPath).Output()
		if err != nil || string(data) != "Export title\n" {
			t.Fatal(err, string(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("original changed", err)
	}
}
