package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/catalog"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/longbai/cloudphotos/oppo"
)

type fixtureWeb struct {
	key                        string
	probes                     atomic.Int32
	stall                      bool
	downloads, previews, opens int
}

func (f *fixtureWeb) Save(string) error { return nil }
func (f *fixtureWeb) Key() string       { return f.key }
func (f *fixtureWeb) Close() error      { return nil }
func (f *fixtureWeb) Download(_ context.Context, _ oppo.Ref) (io.ReadCloser, error) {
	f.downloads++
	return io.NopCloser(strings.NewReader("original")), nil
}
func (f *fixtureWeb) List(_ context.Context, op, cursor, album string) (oppo.Page, error) {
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
	var page oppo.Page
	err := json.Unmarshal([]byte(body), &page)
	return page, err
}
func (f *fixtureWeb) Preview(_ context.Context, _ oppo.Ref, _ bool) ([]byte, error) {
	f.previews++
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	return buf.Bytes(), err
}

func TestOPPOCloud(t *testing.T) {
	cfg := t.TempDir()
	file := filepath.Join(cfg, "places.csv")
	if err := os.WriteFile(file, []byte("name_zh,name_en,lat,lon\n合肥,Hefei,31.86,117.28\n"), 0600); err != nil {
		t.Fatal(err)
	}
	web := &fixtureWeb{key: "oppo-account"}
	run := func(success bool, args ...string) string {
		t.Helper()
		var out, log bytes.Buffer
		a := &App{Out: &out, Err: &log, Provider: storage.OPPO, openOPPO: func(_ context.Context, dir string, login bool) (source.OPPOWeb, error) {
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
	if got := run(true, "query", "--details", "--json", "--id", "a"); !strings.Contains(got, `"LensModel": "Prime"`) || !strings.Contains(got, `"Model": "Cam"`) || !strings.Contains(got, `"address_en": "Hefei"`) || web.probes.Load() != 2 {
		t.Fatal(got, web.probes.Load())
	}
	if run(true, "query", "--count") != "2" || run(true, "uuid", "--album", "Trip", "--only-photos") != "a" || run(true, "uuid", "--place", "合肥") != "a" {
		t.Fatal("wrong index")
	}
	if web.opens != 3 || web.downloads != 0 {
		t.Fatal("unexpected network access")
	}
	// Simulate an existing GPS-only index, including a photo with known coordinates.
	db, err := catalog.Open(cfg, "default", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.DB.Exec("DROP TABLE photo_exif")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	run(true, "scan", "--gps-only")
	if got := run(true, "query", "--details", "--json", "--id", "a"); !strings.Contains(got, `"LensModel": "Prime"`) || web.probes.Load() != 3 {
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
	web.key = "oppo-other"
	run(false, "scan")
	run(false, "thumb", "--id", "b")
	run(false, "export", t.TempDir(), "--id", "a", "--original-only")
	if web.downloads != 1 || web.previews != 1 {
		t.Fatal("cross-account fetch")
	}
	if _, err := os.Stat(filepath.Join(cfg, "session.json")); !os.IsNotExist(err) {
		t.Fatal("Huawei session created")
	}
}

func CameraFixture() []byte {
	b := make([]byte, 68)
	copy(b, "II*\x00")
	u16 := func(i int, n uint16) { binary.LittleEndian.PutUint16(b[i:], n) }
	u32 := func(i int, n uint32) { binary.LittleEndian.PutUint32(b[i:], n) }
	u32(4, 8)
	u16(8, 2)
	u16(10, 0x110)
	u16(12, 2)
	u32(14, 4)
	copy(b[18:], "Cam")
	u16(22, 0x8769)
	u16(24, 4)
	u32(26, 1)
	u32(30, 38)
	u16(38, 1)
	u16(40, 0xa434)
	u16(42, 2)
	u32(44, 6)
	u32(48, 56)
	copy(b[56:], "Prime")
	return append([]byte("\xff\xd8\xff\xe1\x00\x4cExif\x00\x00"), b...)
}
func (f *fixtureWeb) ReadRange(_ context.Context, ref oppo.Ref, start, n int64) ([]byte, int64, error) {
	f.probes.Add(1)
	data := CameraFixture()
	if ref.Media == 3 {
		data = []byte("video")
	}
	size := int64(len(data))
	return data[start:min(start+n, size)], size, nil
}

func TestOPPOLoginDefaultsToQR(t *testing.T) {
	a := &App{Provider: storage.OPPO}
	login, _, err := NewRoot(a).Find([]string{"auth", "login"})
	if err != nil || a.browserLogin {
		t.Fatal("expected QR login by default", err)
	}
	if err := login.ParseFlags([]string{"--browser"}); err != nil || !a.browserLogin {
		t.Fatal("expected explicit browser login", err)
	}
}
