package exporter

import (
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/apple/photos"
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
	a := photos.Asset{Width: 100, Height: 80, Date: time.Date(2022, 3, 4, 5, 6, 7, 0, time.FixedZone("", 28800)), Location: &[2]float64{-33.5, 121.25}}
	a.Rating = 4
	a.Faces = []photos.Face{{Name: "X, Y", X: .3, Y: .5, Size: .2}}
	if err := (MetadataOptions{Rating: true, GPS: true, Faces: true}).Write(path, a, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + "_original"); err != nil {
		t.Fatal(err)
	}
	if err := (MetadataOptions{DatesOnly: true}).Write(path, a, false); err != nil {
		t.Fatal(err)
	}
	data, err := exec.Command("exiftool", "-j", "-n", "-GPSLatitude", "-GPSLongitude", "-Rating", "-RegionName", "-DateTimeOriginal", "-OffsetTimeOriginal", path).Output()
	var got []map[string]any
	if err != nil || json.Unmarshal(data, &got) != nil || len(got) != 1 {
		t.Fatal(err, string(data))
	}
	for k, v := range map[string]any{"GPSLatitude": -33.5, "GPSLongitude": 121.25, "Rating": float64(4), "RegionName": "X, Y", "OffsetTimeOriginal": "+08:00", "DateTimeOriginal": "2022:03:04 05:06:07"} {
		if got[0][k] != v {
			t.Error(k, string(data))
		}
	}
}
