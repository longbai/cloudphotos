package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalLibraryWorkflow(t *testing.T) {
	cfg, src, dest := t.TempDir(), t.TempDir(), t.TempDir()
	buildABC(t, src, []string{"alb-cam", "alb-trip"})
	run := func(args ...string) string {
		t.Helper()
		out, stderr, code, err := runCLI(t, cfg, args...)
		if code != 0 {
			t.Fatalf("%v: %v %s", args, err, stderr)
		}
		return strings.TrimSpace(out)
	}
	check := func(want string, args ...string) {
		t.Helper()
		if got := run(args...); !strings.Contains(got, want) {
			t.Fatalf("%v: want %q in %q", args, want, got)
		}
	}
	run("scan", "--source", src, "--digest")
	run("import", "--profile", "copy", src, "--digest")
	check("Matched originals: 3", "compare", "copy")
	run("edit", "--id", "asset-A", "--set-title", "Test")
	if run("query", "--local-edits", "--count") != "0" {
		t.Fatal("preview wrote edits")
	}
	run("edit", "--id", "asset-A", "--set-title", "Test", "--add-album", "Local", "--add-keyword", "Lake", "--add-person", "Ada", "--set-gps", "30.259,120.139", "--apply")
	run("timewarp", "--id", "asset-B", "--set-time", "2025-03-01T10:02:00", "--apply")
	run("timewarp", "--id", "asset-C", "--set-time", "2025-03-01T10:04:00", "--apply")
	run("scan", "--digest")
	check("asset-A", "uuid", "--album", "Local", "--keyword", "Lake", "--person", "Ada", "--place", "西湖", "--ext", "JPG", "--regex", "^Tes", "--match-template", "{title}")
	check("asset-A", "inspect", "asset-A")
	if run("uuid", "--near", "30.259,120.139", "--radius-km", "0.1") != "asset-A" {
		t.Fatal("near mismatch")
	}
	if run("query", "--near", "33.2,121.1", "--count") != "0" {
		t.Fatal("distant match")
	}
	check("1 of 3", "add-locations", "--window", "3m", "--apply")
	check("0 of 3", "add-locations", "--window", "3m", "--apply")
	if run("uuid", "--inferred-gps") != "asset-B" {
		t.Fatal("inference should not chain")
	}
	check("asset-A", "uuid", "--regex", "^A[.]jpg$")
	run("sync", "default", "--profile", "copy", "--apply", "--id", "asset-A")
	check("asset-A", "uuid", "--profile", "copy", "--album", "Local", "--person", "Ada")
	run("edit", "--inferred-gps", "--reset-gps", "--apply")
	if run("query", "--inferred-gps", "--count") != "0" {
		t.Fatal("inferred GPS reset failed")
	}
	check("10:02:00", "inspect", "asset-B")
	run("timewarp", "--id", "asset-B", "--shift", "-1h", "--offset", "+07:00", "--apply")
	check("09:02:00", "inspect", "asset-B")
	check("+07:00", "inspect", "asset-B")
	run("export", dest, "--id", "asset-A", "--sidecar", "json", "--sidecar", "xmp")
	check("3", "exportdb", dest, "--details")
	media := filepath.Join(dest, "2025", "03", "A.jpg")
	b, err := os.ReadFile(media + ".json")
	var doc struct {
		Latitude float64
		Title    string
	}
	if err != nil || json.Unmarshal(b, &doc) != nil || doc.Latitude != 30.259 || doc.Title != "Test" {
		t.Fatal("sidecar metadata", err)
	}
	x, err := os.ReadFile(media + ".xmp")
	if err != nil || !strings.Contains(string(x), "exif:GPSLatitude") {
		t.Fatal("GPS missing from XMP")
	}
	writeFile(t, filepath.Join(dest, "extra.jpg"), []byte("extra"))
	if run("orphans", dest) != "extra.jpg" {
		t.Fatal("unexpected orphan report")
	}
	run("edit", "--id", "asset-A", "--reset", "--apply")
	if run("query", "--id", "asset-A", "--local-edits", "--count") != "0" {
		t.Fatal("reset failed")
	}
	for _, args := range [][]string{{"edit", "--set-gps", "999,1", "--apply"}, {"timewarp", "--shift", "0s"}, {"query", "--regex", "["}, {"export", dest, "--retry", "-1"}} {
		if _, _, code, _ := runCLI(t, cfg, args...); code == 0 {
			t.Fatal("invalid option accepted", args)
		}
	}
}
