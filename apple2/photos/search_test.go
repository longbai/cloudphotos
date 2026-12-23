package photos

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
)

func writeDB(t *testing.T, path, q string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

func TestSearch(t *testing.T) {
	for _, name := range []string{"psi", "leo"} {
		t.Run(name, func(t *testing.T) {
			_, path, err := Resolve(testlib.New(t, false))
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(filepath.Dir(path), "search")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			q := `CREATE TABLE assets(uuid_0,uuid_1);INSERT INTO assets VALUES(1,2);
 CREATE TABLE groups(category,content_string);INSERT INTO groups VALUES(1500,'Tree'),(12,'Australia');
 CREATE TABLE ga(assetid,groupid);INSERT INTO ga VALUES(1,1),(1,2),(1,1);`
			if name == "leo" {
				q = `CREATE TABLE lexicon(lexeme_id,category,content);
 INSERT INTO lexicon VALUES(1,4000,'Tree'),(2,2160,'Australia');
 CREATE TABLE items(type,identifier,lexeme_ids);
 INSERT INTO items VALUES(1,'01000000-0000-0000-0200-000000000000',x'010000000200000001000000');`
			}
			writeDB(t, filepath.Join(dir, name+".sqlite"), q)
			index, err := readSearch(path)
			if err != nil {
				t.Fatal(err)
			}
			terms := index["01000000-0000-0000-0200-000000000000"]
			a := Asset{Terms: terms}
			if !(Filter{Address: "australia"}).matches(a) || (Filter{Address: "Austr"}).matches(a) || !(Filter{Place: []string{"Austr"}}).matches(a) {
				t.Fatal("wrong address matching")
			}
			if !slices.Equal(terms.Labels, []string{"Tree"}) || terms.Country != "Australia" {
				t.Fatal(terms)
			}
		})
	}
}

func TestAuditAndDates(t *testing.T) {
	left, path, err := Resolve(testlib.New(t, false))
	if err != nil {
		t.Fatal(err)
	}
	right, p, err := Resolve(testlib.New(t, true))
	if err != nil {
		t.Fatal(err)
	}
	writeDB(t, path, `CREATE TABLE Z_METADATA(Z_UUID,Z_VERSION);INSERT INTO Z_METADATA VALUES('X',1);`)
	v, err := Version(path)
	if err != nil || v.UUID != "X" || v.Table != "ZASSET" {
		t.Fatal(v, err)
	}
	writeDB(t, p, `UPDATE ZGENERICASSET SET ZDATECREATED=123456789012345,ZADDEDDATE=42 WHERE Z_PK=1;
 UPDATE ZGENERICASSET SET ZUUID='BC' WHERE Z_PK=2;`)
	changes, err := Compare(left, right)
	if err != nil || !slices.Equal(changes, []Change{{"AA", "changed"}, {"BB", "removed"}, {"BC", "added"}}) {
		t.Fatal(changes, err)
	}
	err = Walk(right, p, Filter{Favorite: true}, func(a Asset) error {
		if a.DateSource != "added" || a.Date.Unix() != 978307242 {
			t.Fatal(a.Date, a.DateSource)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, source := assetDate(sql.NullFloat64{}, sql.NullFloat64{}, 0); source != "unknown" {
		t.Fatal(source)
	}
}
