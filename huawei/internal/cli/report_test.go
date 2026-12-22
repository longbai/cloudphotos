package cli_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/cli"
	gallery "github.com/longbai/cloudphotos/internal/gallery/cli"
)

func TestNativeReports(t *testing.T) {
	cfg, src := t.TempDir(), t.TempDir()
	buildABC(t, src, []string{"alb-cam", "alb-trip"})
	run := func(args ...string) string {
		t.Helper()
		out, stderr, code, err := runCLI(t, cfg, args...)
		if code != 0 {
			t.Fatalf("%v: %v %s", args, err, stderr)
		}
		return out
	}
	run("scan", "--source", src)
	ids := filepath.Join(t.TempDir(), "ids")
	writeFile(t, ids, []byte("# test\nasset-C\n\nasset-B\r\n"))
	empty := filepath.Join(t.TempDir(), "empty")
	writeFile(t, empty, []byte("# nothing\n"))
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"asset-A\n", []string{"uuid", "--uuid", "asset-A", "--uuid", "asset-B", "--skip-uuid", "asset-B"}},
		{"asset-B\n", []string{"uuid", "--uuid-from-file", ids, "--only-photos"}},
		{"asset-A\n", []string{"uuid", "--skip-uuid-from-file", ids}},
		{"0\n", []string{"query", "--uuid-from-file", empty, "--count"}},
		{"1\n", []string{"query", "--before", "2025-03-02", "--count"}},
		{"2\n", []string{"query", "--to-date", "2025-03-02", "--count"}},
		{"asset-B\n", []string{"uuid", "--from-time", "11:00", "--to-time", "12:00:00", "--in-album"}},
		{"asset-A\n", []string{"uuid", "--from-date", "2025-03-01T02:00:00Z", "--to-date", "2025-03-02T11:00:00"}},
		{"asset-A\n", []string{"uuid", "--name", "a.jpg", "-i"}},
		{"", []string{"uuid", "--case-sensitive", "--name", "a.jpg"}},
		{"2025/03/01 A.jpg\n", []string{"query", "--quiet", "--print", "{created.year}/{created.mm}/{created.dd} {original_name}.{ext}", "--uuid", "asset-A"}},
		{"asset-A 相机 无地址\n", []string{"template", "--uuid", "asset-A", "-T", "{uuid} {album} {place.name,无地址}"}},
	} {
		if got := run(tc.args...); got != tc.want {
			t.Errorf("%v: got %q want %q", tc.args, got, tc.want)
		}
	}
	var out bytes.Buffer
	root := cli.NewRoot(&cli.App{App: gallery.App{Out: &out, Err: &out}})
	root.SetIn(strings.NewReader("# test\nasset-C\n"))
	root.SetArgs([]string{"uuid", "--config-dir", cfg, "--uuid-from-file", "-"})
	if err := root.Execute(); err != nil || out.String() != "asset-C\n" {
		t.Fatalf("stdin: %v %s", err, out.String())
	}

	var rows []map[string]any
	got := run("query", "--json", "--only-movies")
	var result struct{ Items []map[string]any }
	if json.Unmarshal([]byte(got), &result) != nil || len(result.Items) != 1 || result.Items[0]["id"] != "asset-C" || result.Items[0]["type"] != "video" {
		t.Fatal(got)
	}
	got = run("query", "--json", "--uuid", "asset-A", "-f", "key", "{uuid}", "--field", "name", "{original_name}")
	if json.Unmarshal([]byte(got), &rows) != nil || len(rows) != 1 || rows[0]["key"] != "asset-A" || rows[0]["name"] != "A" {
		t.Fatal(got)
	}
	got = run("dump", "--limit", "1")
	records, err := csv.NewReader(strings.NewReader(got)).ReadAll()
	if err != nil || len(records) != 2 || len(records[0]) != 17 || records[0][0] != "id" {
		t.Fatal(got)
	}
	got = run("albums", "-s", "--json")
	var albums struct{ Items []struct{ Count int } }
	if json.Unmarshal([]byte(got), &albums) != nil || len(albums.Items) != 2 || albums.Items[0].Count != 2 {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"query", "--field", "oops"}, {"query", "--from-time", "25:00"}, {"query", "--not-in-album", "--album", "相机"}, {"query", "--uuid-from-file", ids + "missing"}, {"export", t.TempDir(), "--export-by-date", "--directory", "abc"}} {
		if _, _, code, _ := runCLI(t, cfg, args...); code == 0 {
			t.Errorf("accepted %v", args)
		}
	}
	dest := t.TempDir()
	run("export", dest, "--uuid", "asset-A", "--no-progress", "--export-by-date", "--filename", "{id}-{stem}.{ext}")
	b, err := os.ReadFile(filepath.Join(dest, "2025", "03", "01", "asset-A-A.jpg"))
	if err != nil || string(b) != "content-A-photo" {
		t.Fatalf("export: %v", err)
	}
}
