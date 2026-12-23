package exporter

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestExport(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "backup")
	var out, log bytes.Buffer
	opts := Options{Dry: true, Sidecar: "json", Dated: true}
	run := func() {
		t.Helper()
		out.Reset()
		log.Reset()
		if err := Run(root, path, dest, photos.Filter{}, opts, &out, &log); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(log.String(), "missing=1") {
			t.Fatal(log.String())
		}
	}
	run()
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("dry run created files")
	}
	preview := out.String()
	opts.Dry = false
	run()
	if out.String() != preview {
		t.Fatal(preview, out.String())
	}
	name := filepath.Join(dest, "2000/12/31/a,b.jpg")
	check := func(p, want string) {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil || string(b) != want {
			t.Fatal(p, string(b), err)
		}
	}
	check(name, "original")
	b, err := os.ReadFile(name + ".json")
	if err != nil || !json.Valid(b) {
		t.Fatal(err, string(b))
	}
	if err := os.WriteFile(name, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	run()
	check(name, "keep")
	check(filepath.Join(filepath.Dir(name), "a,b_1.jpg"), "original")
	opts = Options{Name: "{uuid}-{title}-{original_name}", Directory: "{created.year}/{created.mm}"}
	run()
	check(filepath.Join(dest, "2000/12/AA-Spring-a,b.jpg"), "original")
}

func TestSafety(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	for _, o := range []Options{{Sidecar: "xml"}, {Directory: "../escape"}, {Directory: "/tmp"}, {Name: "../bad"}, {Name: "{invalid}"}, {Dated: true, Directory: "x"}} {
		if Run(root, path, dest, photos.Filter{}, o, io.Discard, io.Discard) == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	link := filepath.Join(dest, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, filepath.Join(link, "out")} {
		if _, err := destination(root, p); err == nil {
			t.Fatal(p)
		}
	}
	if Run(root, path, dest, photos.Filter{}, Options{Directory: "link"}, io.Discard, io.Discard) == nil {
		t.Fatal("followed external symlink")
	}
	r, err := os.OpenRoot(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	fail := errors.New("disk full")
	err = writeNew(r, "failed", func(w io.Writer) error { return fail })
	if !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if _, err = r.Stat("failed"); !os.IsNotExist(err) {
		t.Fatal("partial output remains")
	}
}

func TestUpdate(t *testing.T) {
	root, path, err := photos.Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	for _, sidecar := range []string{"", "json"} {
		opts := Options{Update: true, Sidecar: sidecar}
		for _, want := range []string{"files=1", "skipped=1"} {
			var log bytes.Buffer
			if err := Run(root, path, dest, photos.Filter{}, opts, io.Discard, &log); err != nil || !strings.Contains(log.String(), want) {
				t.Fatal(err, log.String())
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dest, "a,b.jpg"), []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(root, path, dest, photos.Filter{}, Options{Update: true}, &out, io.Discard); err != nil || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}
