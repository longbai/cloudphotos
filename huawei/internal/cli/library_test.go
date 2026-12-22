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
	check("asset-A", "inspect", "asset-A")
	check("asset-A", "uuid", "--regex", "^A[.]jpg$", "--keyword", "travel")
	if run("query", "--near", "33.2,121.1", "--count") != "0" {
		t.Fatal("distant match")
	}
	run("export", dest, "--id", "asset-A", "--sidecar", "json", "--sidecar", "xmp")
	check("3", "exportdb", dest, "--details")
	media := filepath.Join(dest, "2025", "03", "A.jpg")
	b, err := os.ReadFile(media + ".json")
	var doc struct {
		Latitude *float64
		Title    string
	}
	if err != nil || json.Unmarshal(b, &doc) != nil || doc.Latitude != nil || doc.Title != "" {
		t.Fatal("sidecar metadata", err)
	}
	x, err := os.ReadFile(media + ".xmp")
	if err != nil || strings.Contains(string(x), "exif:GPSLatitude") {
		t.Fatal("unexpected GPS in XMP")
	}
	writeFile(t, filepath.Join(dest, "extra.jpg"), []byte("extra"))
	if run("orphans", dest) != "extra.jpg" {
		t.Fatal("unexpected orphan report")
	}
	for _, args := range [][]string{{"edit", "--set-gps", "999,1", "--apply"}, {"timewarp", "--shift", "0s"}, {"query", "--regex", "["}, {"export", dest, "--retry", "-1"}} {
		if _, _, code, _ := runCLI(t, cfg, args...); code == 0 {
			t.Fatal("invalid option accepted", args)
		}
	}
}
