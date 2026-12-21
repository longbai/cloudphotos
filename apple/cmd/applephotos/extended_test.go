package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/testlib"
)

func TestPortableCLI(t *testing.T) {
	lib := testlib.New(t, false)
	work := t.TempDir()
	snap := filepath.Join(work, "Saved #1.sqlite")
	config := filepath.Join(work, "filter.json")
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"", []string{"snap", snap, "-l", lib}},
		{"[]", []string{"diff", lib, snap, "--json"}},
		{"Spring", []string{"grep", "-i", "spring", "-l", snap}},
		{"", []string{"query", "--favorite", "--save-config", config, "--config-only"}},
		{"AA", []string{"query", "--load-config", config, "-l", lib}},
		{"DD", []string{"query", "--deleted-only", "-l", lib}},
		{"BB", []string{"query", "--not-favorite", "--newest-first", "--year", "2001", "-l", lib}},
		{"AA", []string{"query", "--query-eval", "favorite && width > 10", "--regex", "Spr.*", "-l", lib}},
		{"20001231-Sp_ing", []string{"template", "{created.strftime(%Y%m%d)}-{title|replace(r,_)}", "--limit", "1", "-l", lib}},
		{"_arguments", []string{"shell-completion", "zsh"}},
		{"install", []string{"update", "--dry-run"}},
		{"plain", []string{"theme", "list"}},
	} {
		var b bytes.Buffer
		if err := Run(tc.args, &b, io.Discard); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Errorf("%v: %v, %s", tc.args, err, b.String())
		}
	}
}
func TestAutomaticEditAndUndo(t *testing.T) {
	lib := testlib.New(t, false)
	db, err := sql.Open("sqlite", filepath.Join(lib, "database", "Photos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	second := "00000000-0000-0000-0000-000000000002"
	if _, err = db.Exec(`UPDATE ZASSET SET ZUUID=?,ZLATITUDE=12,ZLONGITUDE=34 WHERE Z_PK=1`, testID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE ZASSET SET ZUUID=? WHERE Z_PK=2", second); err != nil {
		t.Fatal(err)
	}
	db.Close()
	var b bytes.Buffer
	if err := action([]string{"add-locations", "-l", lib, "--window", "1h", "--dry-run"}, &b, nil); err != nil || !strings.Contains(b.String(), second) {
		t.Fatal(err, b.String())
	}
	if err := action([]string{"timewarp", testID, "-l", lib, "--timezone", "Asia/Shanghai", "--dry-run"}, &b, nil); err != nil {
		t.Fatal(err)
	}
	undo := filepath.Join(t.TempDir(), "undo.json")
	var called []mac.Request
	apply := func(r mac.Request) ([]string, error) { called = append(called, r); return r.IDs, nil }
	if err := action([]string{"batch-edit", "-l", lib, "--save-undo", undo, testID, "--title", "Summer"}, io.Discard, apply); err != nil {
		t.Fatal(err)
	}
	if err := action([]string{"batch-edit", "--undo", undo}, io.Discard, apply); err != nil {
		t.Fatal(err)
	}
	if len(called) != 2 || *called[1].Title != "Spring" {
		t.Fatal(called)
	}
	data, err := os.ReadFile(undo)
	if err != nil || !json.Valid(data) {
		t.Fatal(err)
	}
}

func TestSyncMatch(t *testing.T) {
	var libs []string
	for i, id := range []string{testID, "00000000-0000-0000-0000-000000000002"} {
		lib := testlib.New(t, false)
		libs = append(libs, lib)
		db, err := sql.Open("sqlite", filepath.Join(lib, "database", "Photos.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE ZASSET SET ZUUID=? WHERE Z_PK=1", id); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if _, err = db.Exec("UPDATE ZADDITIONALASSETATTRIBUTES SET ZTITLE='Other'"); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
	}
	args := []string{"--target", libs[1], "--library", libs[0], "--uuid", testID, "--fields", "title", "--signature", "sha256", "--dry-run"}
	if syncMetadata(args, io.Discard, nil) == nil {
		t.Fatal("unhandled conflict")
	}
	var b bytes.Buffer
	if err := syncMetadata(append(args, "--conflict", "source"), &b, nil); err != nil || !strings.Contains(b.String(), "00000000-0000-0000-0000-000000000002") {
		t.Fatal(b.String(), err)
	}
}
