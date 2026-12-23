package exporter

import (
	"bytes"
	"database/sql"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestVariants(t *testing.T) {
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
	for rel, data := range map[string]string{"resources/renders/A/AA_1_201_a.heic": "edited", "originals/A/a_3.mov": "live", "originals/A/a_4.dng": "raw"} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	dest := t.TempDir()
	opts := Options{Name: "{title|upper,{original_name}}{favorite?#,}", Directory: "{album|lower}", Update: true}
	filter := photos.Filter{Live: true, Edited: true}
	var log bytes.Buffer
	if err := Run(root, path, dest, filter, opts, io.Discard, &log); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"SPRING#.jpg": "original", "SPRING#_edited.heic": "edited", "SPRING#.mov": "live", "SPRING#.dng": "raw"} {
		b, err := os.ReadFile(filepath.Join(dest, "旅行", name))
		if err != nil || string(b) != want {
			t.Error(name, err, string(b))
		}
	}
	opts.SkipOriginalIfEdited = true
	opts.SkipRaw = true
	opts.SkipLive = true
	log.Reset()
	if err := Run(root, path, dest, filter, opts, io.Discard, &log); err != nil || !strings.Contains(log.String(), "skipped=1") {
		t.Fatal(err, log.String())
	}
}
func TestDownload(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	var stage string
	opts := Options{Dry: true, Download: func(id, kind, dir string) (string, error) {
		if id != "BB" || kind != "original" {
			t.Fatal(id, kind)
		}
		stage = dir
		p := filepath.Join(dir, "download.mov")
		return p, os.WriteFile(p, []byte("video"), 0600)
	}}
	run := func() error { return Run(root, path, dest, photos.Filter{Missing: true}, opts, io.Discard, io.Discard) }
	if err := run(); err != nil || stage != "" {
		t.Fatal(err, stage)
	}
	opts.Dry = false
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatal("staging data left behind")
	}
	b, err := os.ReadFile(filepath.Join(dest, "b.mov"))
	if err != nil || string(b) != "video" {
		t.Fatal(err, string(b))
	}
	opts.Download = func(string, string, string) (string, error) { return "", errors.New("offline") }
	if err := run(); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatal(err)
	}
}
func TestTemplate(t *testing.T) {
	a := photos.Asset{Filename: "中文.JPG", Keywords: []string{"A/B"}}
	s, err := Render("{title,{original_name}}-{keyword|lower}-{favorite?yes,no}", a)
	if err != nil || s != "中文-a_b-no" {
		t.Fatal(s, err)
	}
	for _, p := range []string{"{foo}", "{title|unknown}", "{", "}"} {
		if _, err := Render(p, a); err == nil {
			t.Fatal(p)
		}
	}
}

func TestXMP(t *testing.T) {
	data, err := sidecarData("xmp", photos.Asset{Title: "a < b & c", Keywords: []string{"a", "中文"}})
	if err != nil || !bytes.Contains(data, []byte("a &lt; b &amp; c")) {
		t.Fatal(err, string(data))
	}
	if err := xml.Unmarshal(data, new(struct{})); err != nil {
		t.Fatal(err)
	}
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	for _, want := range []string{"files=1", "skipped=1"} {
		var log bytes.Buffer
		if err := Run(root, path, dest, photos.Filter{Favorite: true}, Options{Sidecar: "xmp", Update: true}, io.Discard, &log); err != nil || !strings.Contains(log.String(), want) {
			t.Fatal(err, log.String())
		}
	}
}
