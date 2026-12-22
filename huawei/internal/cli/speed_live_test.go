//go:build live

package cli_test

import (
	"os"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/storage"
)

func TestLiveReadMetadataBatch(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HUAWEI") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_HUAWEI=1 for live Huawei tests")
	}
	cfg, err := storage.Huawei.Dir()
	if err != nil {
		t.Fatal(err)
	}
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
		if !a.Missing && !a.MetadataPending && a.Primary() != nil {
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
	results := cloud.ReadMetadataBatch(t.Context(), rs, 2)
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
