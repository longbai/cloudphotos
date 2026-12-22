package cli_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/cli"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	gallery "github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

func runCLI(t *testing.T, cfgDir string, args ...string) (string, string, int, error) {
	t.Helper()
	if cfgDir != "" {
		t.Setenv("HOME", cfgDir)
		t.Setenv("USERPROFILE", cfgDir)
	}
	var out, errBuf bytes.Buffer
	app := &cli.App{App: gallery.App{Out: &out, Err: &errBuf}}
	cmd := cli.NewRoot(app)
	full := append([]string{"--config-dir", cfgDir}, args...)
	cmd.SetArgs(full)
	err := cmd.Execute()
	return out.String(), errBuf.String(), apperr.Code(err), err
}

func writeFile(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildABC creates the standard A/B/C regression fixture from docs/features.md:
//   - A: photo, album 相机, favorite=true
//   - B: live photo (photo + live_video), albums 相机 & 旅行, favorite=unknown (nil)
//   - C: video, album 旅行, favorite=false
func buildABC(t *testing.T, dir string, bAlbums []string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "A.jpg"), []byte("content-A-photo"))
	writeFile(t, filepath.Join(dir, "B.jpg"), []byte("content-B-photo"))
	writeFile(t, filepath.Join(dir, "B.mp4"), []byte("content-B-live-video"))
	writeFile(t, filepath.Join(dir, "C.mp4"), []byte("content-C-video"))
	writeABCIndex(t, dir, bAlbums)
}

func writeABCIndex(t *testing.T, dir string, bAlbums []string) {
	t.Helper()

	favTrue := true
	favFalse := false
	liveTrue := true
	idx := map[string]any{
		"albums": []map[string]string{
			{"id": "alb-cam", "name": "相机"},
			{"id": "alb-trip", "name": "旅行"},
		},
		"assets": []map[string]any{
			{
				"id": "asset-A", "type": "photo", "taken": "2025-03-01T10:00:00+08:00",
				"favorite": &favTrue, "albums": []string{"alb-cam"}, "keywords": []string{"travel"},
				"resources": []map[string]string{{"role": "original", "path": "A.jpg", "quality": "original"}},
			},
			{
				"id": "asset-B", "type": "photo", "taken": "2025-03-02T11:00:00+08:00",
				"live": &liveTrue, "albums": bAlbums,
				"resources": []map[string]string{
					{"role": "original", "path": "B.jpg", "quality": "original"},
					{"role": "live_video", "path": "B.mp4", "quality": "original"},
				},
			},
			{
				"id": "asset-C", "type": "video", "taken": "2025-03-03T12:00:00+08:00",
				"favorite": &favFalse, "albums": []string{"alb-trip"},
				"resources": []map[string]string{{"role": "original", "path": "C.mp4", "quality": "original"}},
			},
		},
	}
	b, _ := json.MarshalIndent(idx, "", "  ")
	writeFile(t, filepath.Join(dir, source.IndexFileName), b)
}

func TestRegressionABC(t *testing.T) {
	cfg := t.TempDir()
	srcDir := t.TempDir()
	buildABC(t, srcDir, []string{"alb-cam", "alb-trip"})

	// Scan
	_, _, code, err := runCLI(t, cfg, "scan", "--source", srcDir)
	if code != 0 {
		t.Fatalf("scan failed (code %d): %v", code, err)
	}

	// 1. Multi-album dedup + multi-component counts
	out, _, code, err := runCLI(t, cfg, "query", "--album", "相机", "--album", "旅行", "--year", "2025", "--only-photos", "--count", "--json")
	if code != 0 {
		t.Fatalf("query --count failed: %v", err)
	}
	var cnt struct {
		SchemaVersion int `json:"schema_version"`
		Count         int `json:"count"`
		Files         int `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &cnt); err != nil {
		t.Fatal(err)
	}
	if cnt.SchemaVersion != 1 || cnt.Count != 2 || cnt.Files != 3 {
		t.Fatalf("want count=2 files=3, got %+v", cnt)
	}

	// Dry-run creates nothing
	dest := filepath.Join(t.TempDir(), "export-out")
	out, _, code, err = runCLI(t, cfg, "export", dest, "--album", "相机", "--album", "旅行", "--year", "2025", "--only-photos", "--dry-run", "--report", "-")
	if code != 0 {
		t.Fatalf("dry-run failed: %v", err)
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("dry-run must not create destination %s", dest)
	}
	if len(strings.Split(strings.TrimSpace(out), "\n")) != 3 {
		t.Fatalf("expected 3 JSONL lines in dry-run report, got:\n%s", out)
	}
	// --dry-run with file report must fail with exit 2
	_, _, code, _ = runCLI(t, cfg, "export", dest, "--dry-run", "--report", filepath.Join(t.TempDir(), "r.jsonl"))
	if code != apperr.Usage {
		t.Fatalf("expected exit 2 for --dry-run --report <file>, got %d", code)
	}

	// Real export with sidecar -> 3 media files + 2 sidecars
	out, _, code, err = runCLI(t, cfg, "export", dest, "--album", "相机", "--album", "旅行", "--year", "2025", "--only-photos", "--sidecar", "json", "--json")
	if code != 0 {
		t.Fatalf("export failed (code %d): %v", code, err)
	}
	var exp struct {
		Summary struct {
			Written         int `json:"written"`
			Skipped         int `json:"skipped"`
			SidecarsWritten int `json:"sidecars_written"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Summary.Written != 3 || exp.Summary.SidecarsWritten != 2 {
		t.Fatalf("want 3 media + 2 sidecars written, got %+v", exp.Summary)
	}

	// --skip-live into a second dest -> 2 photo files
	destNoLive := filepath.Join(t.TempDir(), "export-nolive")
	out, _, code, err = runCLI(t, cfg, "export", destNoLive, "--album", "相机", "--album", "旅行", "--year", "2025", "--only-photos", "--skip-live", "--json")
	if code != 0 {
		t.Fatalf("export --skip-live failed: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &exp)
	if exp.Summary.Written != 2 {
		t.Fatalf("want 2 photo files with --skip-live, got %d", exp.Summary.Written)
	}

	// 2. Tri-state --not-favorite returns only C (excludes B whose favorite is unknown)
	out, _, code, err = runCLI(t, cfg, "query", "--not-favorite", "--json")
	if code != 0 {
		t.Fatalf("query --not-favorite failed: %v", err)
	}
	var qres struct {
		Count int `json:"count"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal([]byte(out), &qres)
	if qres.Count != 1 || qres.Items[0].ID != "asset-C" {
		t.Fatalf("want only asset-C for --not-favorite, got %+v", qres)
	}

	// Plain ZIP without favorite capability must return exit 2 for --not-favorite
	zipPath := filepath.Join(t.TempDir(), "plain.zip")
	zf, _ := os.Create(zipPath)
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("IMG_20250101_000000.jpg")
	_, _ = w.Write([]byte("zip-img"))
	zw.Close()
	zf.Close()
	_, _, code, err = runCLI(t, cfg, "--profile", "ziponly", "scan", "--source", zipPath)
	if code != 0 {
		t.Fatalf("zip scan failed: %v", err)
	}
	_, _, code, _ = runCLI(t, cfg, "--profile", "ziponly", "query", "--not-favorite")
	if code != apperr.Usage {
		t.Fatalf("expected exit 2 for unsupported --not-favorite on ZIP, got %d", code)
	}

	// 3. Repeat --update writes 0 media & 0 sidecars
	out, _, code, err = runCLI(t, cfg, "export", dest, "--album", "相机", "--album", "旅行", "--year", "2025", "--only-photos", "--sidecar", "json", "--update", "--json")
	if code != 0 {
		t.Fatalf("repeat --update failed: %v", err)
	}
	exp = struct {
		Summary struct {
			Written         int `json:"written"`
			Skipped         int `json:"skipped"`
			SidecarsWritten int `json:"sidecars_written"`
		} `json:"summary"`
	}{}
	_ = json.Unmarshal([]byte(out), &exp)
	if exp.Summary.Written != 0 || exp.Summary.SidecarsWritten != 0 {
		t.Fatalf("expected 0 writes on unchanged --update, got %+v", exp.Summary)
	}

	// Change only B's albums, rescan, --update -> 0 media, 1 sidecar (B)
	writeABCIndex(t, srcDir, []string{"alb-cam"})
	if _, _, code, err = runCLI(t, cfg, "scan"); code != 0 {
		t.Fatalf("rescan failed: %v", err)
	}
	out, _, code, err = runCLI(t, cfg, "export", dest, "--album", "相机", "--album", "旅行", "--year", "2025", "--only-photos", "--sidecar", "json", "--update", "--json")
	if code != 0 {
		t.Fatalf("metadata-only --update failed: %v", err)
	}
	exp.Summary.Written, exp.Summary.SidecarsWritten = 0, 0
	_ = json.Unmarshal([]byte(out), &exp)
	if exp.Summary.Written != 0 || exp.Summary.SidecarsWritten != 1 {
		t.Fatalf("expected 0 media + 1 sidecar update for B, got %+v", exp.Summary)
	}

	// 5. Offline verify: corrupt A.jpg, delete B.mp4 -> exit 5, accurate report
	aPath := filepath.Join(dest, "2025", "03", "A.jpg")
	bVidPath := filepath.Join(dest, "2025", "03", "B.mp4")
	origA, _ := os.ReadFile(aPath)
	origA[0] ^= 0xFF
	writeFile(t, aPath, origA)
	_ = os.Remove(bVidPath)

	// Run verify with a brand-new empty config dir to prove complete offline independence
	out, _, code, _ = runCLI(t, t.TempDir(), "verify", dest, "--json")
	if code != apperr.Mismatch {
		t.Fatalf("expected exit 5 from verify, got %d", code)
	}
	var vres struct {
		OK        int `json:"ok"`
		Missing   int `json:"missing"`
		Corrupted int `json:"corrupted"`
	}
	_ = json.Unmarshal([]byte(out), &vres)
	if vres.Missing != 1 || vres.Corrupted != 1 {
		t.Fatalf("expected 1 missing + 1 corrupted, got %+v", vres)
	}
}

func TestUpdateErrorsPartialRetry(t *testing.T) {
	cfg := t.TempDir()
	srcDir := t.TempDir()
	buildABC(t, srcDir, []string{"alb-cam", "alb-trip"})

	if _, _, code, err := runCLI(t, cfg, "scan", "--source", srcDir); code != 0 {
		t.Fatalf("scan failed: %v", err)
	}

	// Delete B.mp4 from source *after* scan so export fails only on B's live_video
	bSrc := filepath.Join(srcDir, "B.mp4")
	bData, _ := os.ReadFile(bSrc)
	_ = os.Remove(bSrc)

	dest := filepath.Join(t.TempDir(), "dest")
	_, _, code, _ := runCLI(t, cfg, "export", dest, "--album", "相机", "--only-photos")
	if code != apperr.Partial {
		t.Fatalf("expected exit 4 for partial failure, got %d", code)
	}

	// Restore B.mp4 and retry with --update-errors -> only 1 file written (B.mp4)
	writeFile(t, bSrc, bData)
	out, _, code, err := runCLI(t, cfg, "export", dest, "--album", "相机", "--only-photos", "--update-errors", "--json")
	if code != 0 {
		t.Fatalf("--update-errors failed (code %d): %v", code, err)
	}
	var exp struct {
		Summary struct {
			Written int `json:"written"`
			Skipped int `json:"skipped"`
			Failed  int `json:"failed"`
		} `json:"summary"`
	}
	_ = json.Unmarshal([]byte(out), &exp)
	if exp.Summary.Written != 1 || exp.Summary.Failed != 0 {
		t.Fatalf("expected 1 retried write & 0 failed, got %+v", exp.Summary)
	}

	// Verify everything is clean now
	if _, _, code, err := runCLI(t, t.TempDir(), "verify", dest); code != 0 {
		t.Fatalf("verify after retry failed (code %d): %v", code, err)
	}
}

func TestDuplicatesMissingAmbiguousAlbumAndOverlap(t *testing.T) {
	cfg := t.TempDir()
	srcDir := t.TempDir()
	same := []byte("identical-photo-bytes")
	writeFile(t, filepath.Join(srcDir, "d1", "IMG_001.jpg"), same)
	writeFile(t, filepath.Join(srcDir, "d2", "IMG_001.jpg"), same)
	writeFile(t, filepath.Join(srcDir, "d3", "unique.jpg"), []byte("unique-bytes"))
	idx := map[string]any{
		"albums": []map[string]string{
			{"id": "a1", "name": "Trip"},
			{"id": "a2", "name": "Trip"}, // duplicate name
		},
		"assets": []map[string]any{
			{"id": "id1", "path": "d1/IMG_001.jpg", "taken": "2025-03-01T10:00:00", "albums": []string{"a1"}},
			{"id": "id2", "path": "d2/IMG_001.jpg", "taken": "2025-03-01T10:00:00", "albums": []string{"a2"}},
			{"id": "id3", "path": "d3/unique.jpg", "taken": "2025-03-02T10:00:00", "albums": []string{"a1"}},
		},
	}
	b, _ := json.Marshal(idx)
	writeFile(t, filepath.Join(srcDir, source.IndexFileName), b)

	// Scan with --digest
	if _, _, code, err := runCLI(t, cfg, "scan", "--source", srcDir, "--digest"); code != 0 {
		t.Fatalf("scan --digest failed: %v", err)
	}

	// Ambiguous --album returns exit 2
	_, _, code, err := runCLI(t, cfg, "query", "--album", "Trip")
	if code != apperr.Usage || !strings.Contains(err.Error(), "a1") || !strings.Contains(err.Error(), "a2") {
		t.Fatalf("expected ambiguous album exit 2 listing a1, a2; got code=%d err=%v", code, err)
	}

	// --duplicate finds id1 & id2
	out, _, code, err := runCLI(t, cfg, "query", "--duplicate", "--count", "--json")
	if code != 0 {
		t.Fatalf("query --duplicate failed: %v", err)
	}
	var cnt struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal([]byte(out), &cnt)
	if cnt.Count != 2 {
		t.Fatalf("expected 2 duplicates, got %d", cnt.Count)
	}

	// Overlapping source & dest rejected with exit 2
	_, _, code, _ = runCLI(t, cfg, "export", filepath.Join(srcDir, "sub"))
	if code != apperr.Usage {
		t.Fatalf("expected exit 2 for overlapping dest inside source, got %d", code)
	}

	// Export same-name items -> IMG_001.jpg and IMG_001__<8hex>.jpg
	dest := filepath.Join(t.TempDir(), "exp")
	if _, _, code, err := runCLI(t, cfg, "export", dest); code != 0 {
		t.Fatalf("export failed: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Join(dest, "2025", "03"))
	if len(ents) != 3 {
		t.Fatalf("expected 3 exported files in 2025/03, got %d", len(ents))
	}

	// Remove id3 from source, rescan -> query --missing returns id3
	idx["assets"] = []map[string]any{
		{"id": "id1", "path": "d1/IMG_001.jpg", "taken": "2025-03-01T10:00:00", "albums": []string{"a1"}},
		{"id": "id2", "path": "d2/IMG_001.jpg", "taken": "2025-03-01T10:00:00", "albums": []string{"a2"}},
	}
	b, _ = json.Marshal(idx)
	writeFile(t, filepath.Join(srcDir, source.IndexFileName), b)
	if _, _, code, err := runCLI(t, cfg, "scan"); code != 0 {
		t.Fatalf("rescan failed: %v", err)
	}
	out, _, code, err = runCLI(t, cfg, "query", "--missing", "--count", "--json")
	if code != 0 {
		t.Fatalf("query --missing failed: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &cnt)
	if cnt.Count != 1 {
		t.Fatalf("expected 1 missing item, got %d", cnt.Count)
	}
}

func TestOriginalOnly(t *testing.T) {
	cfg, src, dest := t.TempDir(), t.TempDir(), t.TempDir()
	buildABC(t, src, []string{"alb-cam", "alb-trip"})
	if _, _, code, err := runCLI(t, cfg, "scan", "--source", src); code != 0 {
		t.Fatal(err)
	}
	if _, _, code, err := runCLI(t, cfg, "export", dest, "--only-photos", "--original-only"); code != 0 {
		t.Fatal(err)
	}
	dir := filepath.Join(dest, "2025", "03")
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	for _, id := range []string{"A", "B"} {
		b, err := os.ReadFile(filepath.Join(dir, id+".jpg"))
		if err != nil || string(b) != "content-"+id+"-photo" {
			t.Fatal(err, string(b))
		}
	}
}
