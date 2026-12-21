package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
)

func TestSharedAddressIndex(t *testing.T) {
	cfg, src := t.TempDir(), t.TempDir()
	file := filepath.Join(cfg, "places.csv")
	db := filepath.Join(t.TempDir(), "global.sqlite")
	t.Setenv("HUAWEIPHOTOS_ADDRESS_DB", db)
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
