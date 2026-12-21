//go:build live

package cli_test

import (
	"github.com/longbai/cloudphotos/huaweiphotos/internal/auth"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/catalog"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveGPSBatch(t *testing.T) {
	d, _ := os.UserConfigDir()
	cfg := filepath.Join(d, "huaweiphotos")
	s, err := auth.Load(cfg, "default")
	if err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Open(cfg, "default", false)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := c.LoadActive()
	c.Close()
	if err != nil || snap == nil {
		t.Fatal("snapshot required")
	}
	cloud := source.NewCloud(*s, nil)
	var rs []model.Resource
	var as []*model.Asset
	for i := 24; i < len(snap.Assets); i++ {
		a := &snap.Assets[i]
		if !a.Missing && !a.GPSPending && a.Primary() != nil {
			rs = append(rs, *a.Primary())
			as = append(as, a)
			if len(rs) == 48 {
				break
			}
		}
	}
	if len(rs) < 2 {
		t.Skip("need previously checked files")
	}
	start := time.Now()
	results := cloud.GPSBatch(t.Context(), rs, 2)
	n := 0
	for i, r := range results {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		a := as[i]
		if (a.Latitude == nil) != (r.Lat == nil) || r.Lat != nil && (*a.Latitude != *r.Lat || *a.Longitude != *r.Lon) {
			t.Fatalf("GPS mismatch at item %d", i)
		}
		if r.Lat != nil {
			n++
		}
	}
	t.Logf("%d matched, %d located, %.2f files/s", len(rs), n, float64(len(rs))/time.Since(start).Seconds())
}
