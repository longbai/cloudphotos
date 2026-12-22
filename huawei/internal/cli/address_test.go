package cli_test

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/source"
)

func TestSharedAddressIndex(t *testing.T) {
	cfg, src := t.TempDir(), t.TempDir()
	file := filepath.Join(cfg, "places.csv")
	db := filepath.Join(cfg, "addresses.sqlite")
	t.Setenv("HUAWEIPHOTOS_ADDRESS_FILE", "")
	header := "country,name_zh,name_en,lat,lon,aliases,radius_m\n"
	writeFile(t, file, []byte(header+"TH,曼谷,Bangkok,13.754,100.501,Krung Thep|City,25000\nMY,吉隆坡,Kuala Lumpur,3.141,101.687,KL|City,25000\n"))
	writeFile(t, filepath.Join(src, "A.jpg"), []byte("jpg"))
	writeFile(t, filepath.Join(src, "B.mp4"), []byte("mp4"))
	writeFile(t, filepath.Join(src, source.IndexFileName), []byte(`{"assets":[
 {"id":"a","type":"photo","latitude":13.755,"longitude":100.501,"places":["Original"],"resources":[{"role":"original","path":"A.jpg"}]},
 {"id":"b","type":"video","latitude":3.141,"longitude":101.687,"resources":[{"role":"original","path":"B.mp4"}]}]}`))
	run := func(args ...string) string {
		t.Helper()
		out, stderr, code, err := runCLI(t, cfg, args...)
		if code != 0 {
			t.Fatalf("%v: %v %s", args, err, stderr)
		}
		return strings.TrimSpace(out)
	}
	run("import", src, "--address-file", file)
	run("import", src, "--profile", "other")
	if got := run("address", "reverse", "13.755,100.501", "--json"); !strings.Contains(got, "曼谷") || !strings.Contains(got, "Thailand") {
		t.Fatal(got)
	}
	for _, name := range []string{"曼谷", "bangkok", "泰国", "Thailand"} {
		if got := run("uuid", "--address", name, "--only-photos"); got != "a" {
			t.Fatalf("%s: %s", name, got)
		}
	}
	if run("uuid", "--address", "KL", "--radius-km", "1") != "b" || run("uuid", "--place", "Original") != "a" {
		t.Fatal("alias or original lost")
	}
	if run("query", "--address", "Krung Thep", "--radius-km", "0.01", "--count") != "0" {
		t.Fatal("radius ignored")
	}
	for _, name := range []string{"City", "unknown", ""} {
		if _, _, code, _ := runCLI(t, cfg, "query", "--address", name, "--radius-km", "1"); code == 0 {
			t.Fatalf("accepted %q", name)
		}
	}
	writeFile(t, file, []byte(header+"TH,酒店,Hotel,13.755,100.501,,100\n"))
	run("address", "import", file)
	if run("uuid", "--address", "Hotel") != "a" {
		t.Fatal("nearest point missing")
	}
	run("address", "refresh", "--profile", "other")
	if err := os.Rename(db, db+".offline"); err != nil {
		t.Fatal(err)
	}
	if run("uuid", "--profile", "other", "--address", "酒店") != "a" {
		t.Fatal("not persisted")
	}
	details := run("query", "--address", "马来西亚", "--details", "--json")
	if !strings.Contains(details, `"address_en": "Kuala Lumpur"`) || !strings.Contains(details, `"address_zh": "吉隆坡"`) {
		t.Fatal(details)
	}
}

func TestAutomaticAddressDatabase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GPS2CITY_DB", "HUAWEIPHOTOS_ADDRESS_DB", "HUAWEIPHOTOS_ADDRESS_FILE"} {
		t.Setenv(key, "")
	}
	root := filepath.Join(home, ".cloudphotos")
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("cities15000.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("1\tHefei\tHefei\t合肥\t31.82\t117.23\tP\tPPLA\tCN" + strings.Repeat("\t", 10) + "\n")); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "huawei", "cache", "cities15000.zip"), buf.Bytes())
	lookup := func() {
		t.Helper()
		out, stderr, code, err := runCLI(t, "", "address", "lookup", "合肥")
		if code != 0 || !strings.Contains(out, "Hefei") {
			t.Fatal(out, stderr, err)
		}
	}
	lookup()
	db := filepath.Join(root, "addresses.sqlite")
	if err := os.Rename(db, filepath.Join(root, "huawei", "addresses.sqlite")); err != nil {
		t.Fatal(err)
	}
	lookup()
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal("duplicated existing database", err)
	}
}
