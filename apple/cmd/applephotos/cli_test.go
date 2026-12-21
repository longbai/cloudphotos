package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple/testlib"
)

func TestCommands(t *testing.T) {
	root := testlib.New(t, false)
	for _, tc := range []struct{ cmd, want string }{
		{"info --json", `"total":2`}, {"query --keyword nope --keyword kids --json", `"uuid":"AA"`},
		{"persons", "Sam\t1"}, {"albums", "旅行\t1"}, {"keywords", "KiDs\t1"},
		{"query --only-movies", "b.mov"}, {"dump", "a,b.jpg"}, {"query --uuid unknown --json", "[]"},
		{"--help", "Usage:"}, {"--version", "applephotos"},
	} {
		var b bytes.Buffer
		err := Run(append(strings.Fields(tc.cmd), "-l", root), &b, &b)
		if err != nil || !strings.Contains(b.String(), tc.want) {
			t.Errorf("%s: %s %v", tc.cmd, b.String(), err)
		}
		if strings.Contains(tc.cmd, "--json") && !json.Valid(b.Bytes()) {
			t.Errorf("invalid JSON: %s", b.String())
		}
		if tc.cmd == "dump" {
			rows, err := csv.NewReader(&b).ReadAll()
			if err != nil || len(rows) != 3 || rows[1][2] != "a,b.jpg" {
				t.Error(rows, err)
			}
		}
	}
}
func TestInvalid(t *testing.T) {
	for _, s := range []string{"oops", "query --csv --json", "query --from-date 2025-02-29", "info --only-movies --only-photos", "query --limit -2", "query --from-date 2020-01-01 --to-date 2019-01-01", "export", "info --dry-run", "query --bad"} {
		var b bytes.Buffer
		if Run(strings.Fields(s), &b, &b) == nil {
			t.Error(s)
		}
	}
}

func TestExportCommand(t *testing.T) {
	root := testlib.New(t, false)
	var out, log bytes.Buffer
	err := Run([]string{"-l", root, "export", t.TempDir(), "--favorite", "--dry-run", "--export-by-date", "--sidecar", "json", "--update"}, &out, &log)
	if err != nil || !strings.Contains(filepath.ToSlash(out.String()), "2000/12/31/a,b.jpg") || !strings.Contains(log.String(), "dry-run=true") {
		t.Fatal(err, out.String(), log.String())
	}
}
