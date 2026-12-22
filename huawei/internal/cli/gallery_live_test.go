//go:build live

package cli_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/storage"
)

// Uses an already published cloud snapshot. Limit disk and network usage,
// keep account data out of test output and remove samples on test exit.
func TestLiveGalleryExport(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HUAWEI") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_HUAWEI=1 for live Huawei tests")
	}
	cfg, err := storage.Huawei.Dir()
	if err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Open(cfg, "default", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Binding()
	if err != nil || b == nil || b.Kind != catalog.KindCloud {
		t.Fatal("requires a completed default cloud scan")
	}
	snap, err := c.LoadActive()
	c.Close()
	if err != nil || snap == nil {
		t.Fatal("no active snapshot")
	}
	for _, kind := range []string{"photo", "video"} {
		t.Run(kind, func(t *testing.T) {
			var id string
			for i := range snap.Assets {
				a := &snap.Assets[i]
				r := a.Primary()
				if !a.Missing && a.Type == kind && len(a.Resources) == 1 && r != nil && r.Size > 0 && r.Size <= 5<<20 && r.SHA256 != "" {
					id = a.ID
					break
				}
			}
			if id == "" {
				t.Skip("no small sample with a server digest")
			}
			dest := t.TempDir()
			for pass := 0; pass < 2; pass++ {
				args := []string{"export", dest, "--id", id, "--require-original", "--update", "--json"}
				out, _, code, err := runCLIWithHTTP(t, cfg, nil, args...)
				var result struct {
					Summary struct{ Written, Skipped, Failed int }
				}
				if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Summary.Failed != 0 || result.Summary.Written != 1-pass || result.Summary.Skipped != pass {
					t.Fatalf("export pass %d: exit %d, summary %+v", pass+1, code, result.Summary)
				}
			}
			out, _, code, err := runCLIWithHTTP(t, t.TempDir(), nil, "verify", dest, "--json")
			var v struct{ Total, OK int }
			if err != nil || json.Unmarshal([]byte(out), &v) != nil || v.Total != 1 || v.OK != 1 {
				t.Fatalf("verification failed: exit %d", code)
			}
			t.Log("download, incremental skip, and offline verification passed")
		})
	}
}
