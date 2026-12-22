package catalog

import (
	"strings"
	"testing"
)

func TestAddressPlan(t *testing.T) {
	db, err := Open(t.TempDir(), "default", true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.DB.QueryRow("SELECT count(*) FROM pragma_index_list('assets') WHERE origin!='pk' AND name!='asset_gps_idx'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("EXIF secondary indexes: %d %v", n, err)
	}
	rows, err := db.DB.Query("EXPLAIN QUERY PLAN SELECT id FROM assets a WHERE scan_id=?1"+addressRestriction, 1, "Test City")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var i, parent, extra int
		var detail string
		if err := rows.Scan(&i, &parent, &extra, &detail); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, idx := range []string{"address_zh_idx", "address_en_idx", "country_zh_idx", "country_en_idx", "asset_gps_idx"} {
		if !strings.Contains(strings.Join(steps, "\n"), idx) {
			t.Fatalf("missing %s in %v", idx, steps)
		}
	}
}
