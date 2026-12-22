package oppo

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/gallery/testdata"
)

type fixtureWeb struct {
	key                        string
	probes                     atomic.Int32
	stall, changed             bool
	downloads, previews, opens int
}

func (f *fixtureWeb) Save(string) error { return nil }
func (f *fixtureWeb) Key() string       { return f.key }
func (f *fixtureWeb) Close() error      { return nil }
func (f *fixtureWeb) Download(_ context.Context, _ Ref) (io.ReadCloser, error) {
	f.downloads++
	return io.NopCloser(strings.NewReader("original")), nil
}
func (f *fixtureWeb) List(_ context.Context, op, cursor, album string) (Page, error) {
	var body string
	switch op {
	case "albums":
		body = `{"albums":[{"id":"10","name":"Trip"}],"more":false}`
	case "members":
		body = `{"items":[{"id":"a"}],"more":false}`
	case "photos":
		if cursor == "" || f.stall {
			body = `{"items":[{"id":"a","file":"file-a","name":"A.jpg","media":1,"taken":1735790400000,"lat":31.86,"lon":117.28}],"next":"2","more":true}`
		} else {
			body = `{"items":[{"id":"b","file":"file-b","name":"B.mp4","media":3,"date":"2025-01-02"}],"more":false}`
		}
	}
	if op == "photos" && f.changed {
		if cursor == "" {
			body = `{"items":[{"id":"a","file":"file-a","name":"A.jpg","media":1}],"next":"2","more":true}`
		} else {
			body = `{"items":[{"id":"b","file":"file-b","name":"B.mp4","media":3,"date":"2025-01-02"},{"id":"c","file":"file-c","name":"C.jpg","media":1,"date":"2001-01-01","lat":31.86,"lon":117.28}],"more":false}`
		}
	}
	var page Page
	err := json.Unmarshal([]byte(body), &page)
	return page, err
}
func (f *fixtureWeb) Preview(_ context.Context, _ Ref, _ bool) ([]byte, error) {
	f.previews++
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	return buf.Bytes(), err
}

func TestOPPOCloud(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("HOME", cfg)
	t.Setenv("USERPROFILE", cfg)
	file := filepath.Join(cfg, "places.csv")
	if err := os.WriteFile(file, []byte("name_zh,name_en,lat,lon\n合肥,Hefei,31.86,117.28\n"), 0600); err != nil {
		t.Fatal(err)
	}
	web := &fixtureWeb{key: "oppo-account"}
	run := func(success bool, args ...string) string {
		t.Helper()
		var out, log bytes.Buffer
		a := &App{App: cli.App{Out: &out, Err: &log}, openOPPO: func(_ context.Context, dir string, login bool) (webClient, error) {
			if dir != cfg || login != (args[0] == "auth") {
				t.Fatal(dir, login)
			}
			web.opens++
			return web, nil
		}}
		cmd := NewRoot(a)
		cmd.SetArgs(append([]string{"--config-dir", cfg}, args...))
		if err := cmd.Execute(); (err == nil) != success {
			t.Fatalf("%v: %v %s %s", args, err, log.String(), out.String())
		}
		return strings.TrimSpace(out.String())
	}
	run(true, "auth", "login", "--address-file", file)
	run(true, "scan")
	run(true, "scan", "--gps-only")
	if got := run(true, "query", "--details", "--json", "--id", "a"); !strings.Contains(got, `"lens_model": "Prime"`) || !strings.Contains(got, `"camera_model": "Cam"`) || !strings.Contains(got, `"address_en": "Hefei"`) || web.probes.Load() != 2 {
		t.Fatal(got, web.probes.Load())
	}
	if run(true, "query", "--count") != "2" || run(true, "uuid", "--album", "Trip", "--only-photos") != "a" || run(true, "uuid", "--place", "合肥") != "a" {
		t.Fatal("wrong index")
	}
	if web.opens != 7 || web.downloads != 0 {
		t.Fatal("each read should check the listing once without downloading originals")
	}
	// Simulate an existing GPS-only index, including a photo with known coordinates.
	db, err := catalog.Open(cfg, "default", false)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.DB.QueryRow(`SELECT id FROM assets WHERE lens_model='Prime' AND camera_model='Cam' AND aperture=1.7 AND digital_zoom_ratio=2 AND focal_length_35mm=52 AND focal_length_mm=4.73 AND iso IS NULL`).Scan(&id); err != nil || id != "a" {
		t.Fatal(id, err)
	}
	_, err = db.DB.Exec("UPDATE assets SET metadata_key=NULL,lens_model=NULL WHERE type='photo'")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	run(true, "scan", "--gps-only")
	if got := run(true, "query", "--details", "--json", "--id", "a"); !strings.Contains(got, `"lens_model": "Prime"`) || web.probes.Load() != 3 {
		t.Fatal(got, web.probes.Load())
	}
	web.stall = true
	run(false, "scan")
	if run(true, "query", "--count") != "2" {
		t.Fatal("scan lost snapshot")
	}
	if got := run(true, "thumb", "--id", "a", "--json"); !strings.Contains(got, `"source": "oppo"`) {
		t.Fatal(got)
	}
	run(true, "thumb", "--id", "a", "--local-only")
	if web.previews != 1 {
		t.Fatal("preview cache missed")
	}
	dest := t.TempDir()
	run(true, "export", dest, "--id", "a", "--original-only")
	run(true, "verify", dest)
	if web.downloads != 1 {
		t.Fatal("download count", web.downloads)
	}
	web.stall = false
	web.changed = true
	before := web.probes.Load()
	if got := run(true, "uuid", "--address", "Hefei"); got != "c" || web.probes.Load() != before+2 {
		t.Fatal("expected backdated addition and removal of old coordinates", got, web.probes.Load()-before)
	}
	if got := run(true, "query", "--count"); got != "3" || web.probes.Load() != before+2 {
		t.Fatal("unchanged files were reread", got)
	}
	web.key = "oppo-other"
	run(false, "scan")
	run(false, "thumb", "--id", "b")
	run(false, "export", t.TempDir(), "--id", "a", "--original-only")
	if web.downloads != 1 || web.previews != 1 {
		t.Fatal("cross-account fetch")
	}
	if _, err := os.Stat(filepath.Join(cfg, "session.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected session file")
	}
}

func (f *fixtureWeb) ReadRange(_ context.Context, ref Ref, start, n int64) ([]byte, int64, error) {
	f.probes.Add(1)
	data := testdata.CameraFixture()
	if ref.Media == 3 {
		data = []byte("video")
	}
	size := int64(len(data))
	return data[start:min(start+n, size)], size, nil
}

func TestOPPOLoginDefaultsToQR(t *testing.T) {
	a := &App{}
	login, _, err := NewRoot(a).Find([]string{"auth", "login"})
	if err != nil || a.browserLogin {
		t.Fatal("expected QR login by default", err)
	}
	if err := login.ParseFlags([]string{"--browser"}); err != nil || !a.browserLogin {
		t.Fatal("expected explicit browser login", err)
	}
}
