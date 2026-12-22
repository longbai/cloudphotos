//go:build live

package source

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/storage"
	_ "modernc.org/sqlite"
)

// TestLiveVideoGPS compares cloud fields, MP4 boxes and stored coordinates.
// Only aggregate counts are logged. No original bytes or URLs are retained.
func TestLiveVideoGPS(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HUAWEI") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_HUAWEI=1 for live Huawei tests")
	}
	dir, err := storage.Huawei.Dir()
	if err != nil {
		t.Fatal(err)
	}

	s, err := auth.Load(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	c := NewCloud(*s, nil)
	defer c.Close()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "catalog.sqlite")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, hasGPS := range []bool{true, false} {
		rows, err := db.Query(`SELECT r.name,r.size,r.sha256,r.source_key,r.locator,a.latitude,a.longitude
 FROM assets a JOIN resources r ON a.scan_id=r.scan_id AND a.id=r.asset_id
 WHERE a.scan_id=(SELECT value FROM meta WHERE key='active_scan') AND a.type='video' AND a.missing=0
 AND r.role='original' AND lower(r.name) LIKE '%.mp4' AND (a.latitude IS NOT NULL)=?
 ORDER BY a.taken_local DESC LIMIT ?`, hasGPS, map[bool]int{true: 5, false: 40}[hasGPS])
		if err != nil {
			t.Fatal(err)
		}
		var rs []model.Resource
		var refs []galleryRef
		var coords [][2]sql.NullFloat64
		for rows.Next() {
			var r model.Resource
			var xy [2]sql.NullFloat64
			if err = rows.Scan(&r.Name, &r.Size, &r.SHA256, &r.SourceKey, &r.Locator, &xy[0], &xy[1]); err != nil {
				t.Fatal(err)
			}
			album, id, _ := strings.Cut(r.Locator, "|")
			refs = append(refs, galleryRef{AlbumID: album, UniqueID: id})
			rs = append(rs, r)
			coords = append(coords, xy)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(rs) == 0 {
			continue
		}
		files, err := c.details(t.Context(), refs)
		if err != nil {
			t.Fatal(err)
		}
		links, err := c.gpsLinks(t.Context(), rs)
		if err != nil {
			t.Fatal(err)
		}
		var cloud, embedded, xyz, iso, loci, matched, head, tail, mid, failed int
		for i, r := range rs {
			f := files[refs[i].UniqueID]
			if source.ValidGPS(f.Latitude, f.Longitude) {
				cloud++
			}
			fetch := func(start, n int64) ([]byte, error) { return c.gpsBytes(t.Context(), r, start, n, links[i]) }
			data, e := fetch(0, min(r.Size, source.MetadataWindow))
			if e != nil {
				failed++
				continue
			}
			x, y := source.VideoGPS(data)
			if x != nil {
				head++
			} else if r.Size > source.MetadataWindow {
				end, e := fetch(r.Size-source.MetadataWindow, source.MetadataWindow)
				if e != nil {
					failed++
					continue
				}
				x, y = source.VideoGPS(end)
				if x != nil {
					tail++
					data = end
				} else {
					// Walk the container, skipping large mdat/trak boxes by their declared sizes.
					xx, yy, e := source.MovieMetadataGPS(data, r.Size, fetch)
					if e != nil {
						failed++
						continue
					}
					x, y = xx, yy
					if x != nil {
						mid++
						data = nil
					}
				}
			}
			if x == nil {
				continue
			}
			embedded++
			if lx, _ := source.VideoLoci(data); lx != nil {
				loci++
			}
			if coords[i][0].Valid && math.Abs(coords[i][0].Float64-*x) < 1e-7 && math.Abs(coords[i][1].Float64-*y) < 1e-7 {
				matched++
			}
			if j := bytes.Index(data, []byte("\xa9xyz")); j >= 4 {
				n := int(binary.BigEndian.Uint32(data[j-4:]))
				if n >= 8 && n <= len(data)-(j-4) {
					if xx, yy := source.VideoGPS(data[j+4 : j-4+n]); xx != nil && *xx == *x && *yy == *y {
						xyz++
					}
				}
			}
			if bytes.Contains(data, []byte("com.apple.quicktime.location.ISO6709")) {
				iso++
			}
		}
		t.Logf("indexed=%t sampled=%d cloud=%d embedded=%d xyz=%d loci=%d isoKey=%d identical=%d head=%d tail=%d middle=%d errors=%d", hasGPS, len(rs), cloud, embedded, xyz, loci, iso, matched, head, tail, mid, failed)
		if failed > 0 {
			t.Fail()
		}
	}
}
