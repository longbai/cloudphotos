package importer

import (
	"database/sql"
	"github.com/longbai/cloudphotos/apple/exporter"
	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/longbai/cloudphotos/apple/testlib"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/apple/mac"
)

func TestPlanAndResume(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "旅行")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"A.heic": "photo", "A.MOV": "video", "A.heic.json": `{"title":"旅行","keywords":["Sun"]}`, "B.jpg": "jpeg", "C.jpg": "jpeg", "B.jpg.xmp": `<x:xmpmeta xmlns:x="x"><RDF><Description><title><Alt><li>Hello</li></Alt></title></Description></RDF></x:xmpmeta>`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	o := Options{Walk: true, AutoLive: true, SkipDups: true, SplitFolder: true, Sidecar: "auto", Resume: filepath.Join(t.TempDir(), "checkpoint")}
	plan := func() []Item {
		items, err := Plan([]string{root}, mac.Request{}, o)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	got := plan()
	if len(got) != 3 || len(got[0].Request.Files) != 2 || *got[0].Request.Title != "旅行" || *got[1].Request.Title != "Hello" || got[2].Skip != "duplicate" {
		t.Fatal(got)
	}
	calls := 0
	for range 2 {
		if err := Execute(plan(), o, func(r mac.Request) ([]string, error) { calls++; return []string{"ID"}, nil }, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestPairRenderedPhoto(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"day.heic", "day_edited.jpeg"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := Plan([]string{root}, mac.Request{}, Options{Walk: true, EditedSuffix: "_edited"})
	if err != nil || len(plan) != 1 || filepath.Base(plan[0].Request.EditedFile) != "day_edited.jpeg" {
		t.Fatal(err, plan)
	}
}

func TestRawAndPartialImport(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"X.jpg", "X.DNG"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	o := Options{Walk: true, AutoRaw: true, Resume: filepath.Join(t.TempDir(), "resume")}
	plan := func() []Item {
		p, err := Plan([]string{root}, mac.Request{}, o)
		if err != nil || len(p) != 1 || filepath.Base(p[0].Request.RawFile) != "X.DNG" {
			t.Fatal(err, p)
		}
		return p
	}
	if err := Execute(plan(), o, func(mac.Request) ([]string, error) { return []string{"ABC"}, io.ErrUnexpectedEOF }, io.Discard); err == nil {
		t.Fatal("expected failure")
	}
	if err := Execute(plan(), o, func(r mac.Request) ([]string, error) {
		if r.Action != "batch-edit" || len(r.IDs) != 1 || r.IDs[0] != "ABC" {
			t.Fatal(r)
		}
		return r.IDs, nil
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if plan()[0].Skip != "completed" {
		t.Fatal("not completed")
	}
}

func TestRestoreCompleteResourceSet(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE ZASSET SET ZHASADJUSTMENTS=1,ZPLAYBACKSTYLE=3 WHERE Z_PK=1"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for _, rel := range []string{"resources/renders/A/AA_1_201_a.heic", "resources/renders/A/AA_2_100_a.mov", "resources/adjustments/A/AA.AAE", "originals/A/a_3.mov", "originals/A/a_4.dng"} {
		p := filepath.Join(root, rel)
		if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(p, []byte(rel), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dest := t.TempDir()
	opts := exporter.Options{Catalog: true, Sidecar: "json", Processing: exporter.Processing{AAE: true}}
	if err = exporter.Run(root, path, dest, photos.Filter{UUID: []string{"AA"}}, opts, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	items, err := Plan([]string{dest}, mac.Request{}, Options{Restore: true})
	if err != nil || len(items) != 1 {
		t.Fatal(err, items)
	}
	r := items[0].Request
	if len(r.Files) != 2 || r.EditedFile == "" || r.Adjustment == "" || r.EditedLive == "" || r.RawFile == "" || r.Title == nil || *r.Title != "Spring" {
		t.Fatal(r)
	}
}

func TestVideoAndLiveEdits(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"A.heic", "A.mov", "A_edited.jpg", "A_edited.mov", "B.mp4", "B_edited.mov"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	items, err := Plan([]string{dir}, mac.Request{}, Options{Walk: true, AutoLive: true, EditedSuffix: "_edited"})
	if err != nil || len(items) != 2 || filepath.Base(items[0].Request.EditedLive) != "A_edited.mov" || filepath.Base(items[1].Request.EditedFile) != "B_edited.mov" {
		t.Fatal(items, err)
	}
}
