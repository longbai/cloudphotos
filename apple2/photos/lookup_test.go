package photos

import (
	"database/sql"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestLookupUUIDs(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		root := testlib.New(t, legacy)
		ids := make([]string, 40000)
		ids[0] = "aA"
		ids[1] = "BB' OR 1=1 --"
		ids[len(ids)-1] = "AA"
		assets, err := Query(root, Filter{UUID: ids})
		if err != nil || len(assets) != 1 || assets[0].UUID != "AA" {
			t.Fatal(err, len(assets))
		}
	}
}

func BenchmarkLookupUUID(b *testing.B) {
	root, dbPath, err := Resolve(testlib.New(b, false))
	if err != nil {
		b.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		b.Fatal(err)
	}
	_, err = db.Exec(`WITH RECURSIVE n(i) AS (SELECT 5 UNION ALL SELECT i+1 FROM n WHERE i<10000)
 INSERT INTO ZASSET(Z_PK,ZUUID,ZDIRECTORY,ZFILENAME,ZDATECREATED,ZKIND)
 SELECT i,printf('ID-%05d',i),'A','image.jpg',i,0 FROM n;
 CREATE INDEX assetID ON ZASSET(ZUUID);`)
	if err != nil {
		b.Fatal(err)
	}
	db.Close()
	b.ReportAllocs()
	for b.Loop() {
		n := 0
		err := Walk(root, dbPath, Filter{UUID: []string{"id-10000"}}, func(a Asset) error { n++; return nil })
		if err != nil || n != 1 {
			b.Fatal(err, n)
		}
	}
}
