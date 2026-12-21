package photos

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/apple/testlib"
)

func TestAdvanced(t *testing.T) {
	root, path, err := Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	writeDB(t, path, `UPDATE ZASSET SET ZKINDSUBTYPE=10,ZADDEDDATE=86400 WHERE Z_PK=1;
 CREATE TABLE ZEXTENDEDATTRIBUTES(ZASSET,ZCAMERAMODEL,ZISO);
 INSERT INTO ZEXTENDEDATTRIBUTES VALUES(1,'Example Camera',400);`)
	got, err := Query(root, Filter{Advanced: Advanced{Year: 2000, Flags: map[string]bool{"screenshot": true, "missing": false}, Pattern: regexp.MustCompile("Spr.ng"), Expression: "width == 640 && favorite", ExifFields: map[string]string{"iso": "400"}}})
	if err != nil || len(got) != 1 || got[0].UUID != "AA" || got[0].Exif["Model"] != "Example Camera" {
		t.Fatal(got, err)
	}
	trash, err := Query(root, Filter{Advanced: Advanced{DeletedOnly: true}})
	if err != nil || len(trash) != 1 || !trash[0].Deleted {
		t.Fatal(trash, err)
	}
	if err := os.MkdirAll(filepath.Join(root, "originals/B"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "originals/B/b.mov"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	dup, err := Query(root, Filter{Advanced: Advanced{Duplicate: true}})
	if err != nil || len(dup) != 2 {
		t.Fatal(dup, err)
	}
	dst := filepath.Join(t.TempDir(), "snap #1.sqlite")
	if err := Snapshot(root, dst); err != nil {
		t.Fatal(err)
	}
	if err := Snapshot(root, dst); err == nil {
		t.Fatal("overwrote snapshot")
	}
	found := 0
	if err := Grep(dst, regexp.MustCompile("Spring"), func(m Match) error { found++; return nil }); err != nil || found != 1 {
		t.Fatal(err, found)
	}
	if diff, err := Compare(root, dst); err != nil || len(diff) != 0 {
		t.Fatal(err, diff)
	}
}

func TestLegacy(t *testing.T) {
	for _, db := range []string{"database/Library.apdb", "Database/apdb/Library.apdb"} {
		root := t.TempDir()
		path := filepath.Join(root, db)
		for _, dir := range []string{filepath.Dir(path), filepath.Join(root, "Masters")} {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}
		writeDB(t, path, `CREATE TABLE RKVersion(uuid,masterId,imageDate,name,isFlagged);INSERT INTO RKVersion VALUES('A',1,0,'Legacy',1);
 CREATE TABLE RKMaster(modelId,imagePath,type);INSERT INTO RKMaster VALUES(1,'photo.jpg','IMGT');`)
		if err := os.WriteFile(filepath.Join(root, "Masters/photo.jpg"), []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Query(root, Filter{Favorite: true})
		if err != nil || len(got) != 1 || got[0].Missing || got[0].Title != "Legacy" {
			t.Fatal(got, err)
		}
	}
}

func TestLocations(t *testing.T) {
	base := time.Now()
	var assets []Asset
	for i, id := range []string{"A", "B", "C"} {
		assets = append(assets, Asset{UUID: id, Date: base.Add(time.Duration(i) * time.Minute), DateSource: "created"})
	}
	assets[0].Location = &[2]float64{1, 2}
	assets[2].Location = &[2]float64{3, 4}
	got := NearestLocations(assets, time.Minute)
	if len(got) != 1 || got[0].Source != "A" || got[0].UUID != "B" {
		t.Fatal(got)
	}
	if len(NearestLocations(assets, time.Second)) != 0 {
		t.Fatal("outside window")
	}
}
