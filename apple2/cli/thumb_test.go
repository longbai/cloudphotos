package cli

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestThumbnailLocalFirst(t *testing.T) {
	root, _, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "resources", "derivatives", "A")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, width := range map[string]int{"AA_1_5005_c.jpeg": 320, "AA_1_201_a.jpeg": 1400} {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, 32)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		cmd, want string
		flags     []string
	}{
		{"some", "AA_1_5005_c.jpeg", []string{"--only-photos"}},
		{"thumb", "AA_1_201_a.jpeg", []string{"--id", "AA", "--large"}},
		{"thumbnail", "AA_1_5005_c.jpeg", []string{"--uuid", "AA"}},
	} {
		var b bytes.Buffer
		if err := Run(append([]string{tc.cmd, "-l", root, "--json", "--local-only"}, tc.flags...), &b, io.Discard); err != nil {
			t.Fatal(err)
		}
		var result struct{ Items []thumbItem }
		if err := json.Unmarshal(b.Bytes(), &result); err != nil || len(result.Items) != 1 {
			t.Fatal(err, b.String())
		}
		got := result.Items[0]
		if !got.Cached || got.Source != "library" || got.Path != filepath.Join(dir, tc.want) {
			t.Fatal(got)
		}
	}
	for _, args := range [][]string{{"thumb", "--large"}, {"thumb", "--limit", "101"}, {"thumb", "--offset", "-1"}, {"query", "--local-only"}} {
		if err := Run(append(args, "-l", root), io.Discard, io.Discard); err == nil {
			t.Fatal(args)
		}
	}
}

func TestPreviewFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root, db, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err = png.Encode(&data, image.NewGray(image.Rect(0, 0, 12, 12))); err != nil {
		t.Fatal(err)
	}
	calls := 0
	fetch := func(id string, large bool) ([]byte, error) {
		calls++
		if id == "" || large {
			t.Fatal(id, large)
		}
		return data.Bytes(), nil
	}
	o := options{json: true, Filter: photos.Filter{Limit: 1}}
	for i := 0; i < 3; i++ {
		var b bytes.Buffer
		err = thumbnails(root, db, o, 1, false, i != 1, fetch, &b)
		var got struct {
			Items         []thumbItem
			Total, Failed int
		}
		if e := json.Unmarshal(b.Bytes(), &got); e != nil || len(got.Items) != 1 || got.Total != 2 {
			t.Fatal(e, err, b.String())
		}
		item := got.Items[0]
		if i == 0 {
			if err == nil || got.Failed != 1 || calls != 0 || item.Path != "" {
				t.Fatal(err, got)
			}
			continue
		}
		if err != nil || calls != 1 || item.Cached != (i == 2) || item.Source != "photokit" {
			t.Fatal(err, got, calls)
		}
		stored, e := os.ReadFile(item.Path)
		if e != nil || !bytes.Equal(stored, data.Bytes()) {
			t.Fatal(e)
		}
	}
}
