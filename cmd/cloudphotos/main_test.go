package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple/testlib"
)

func execute(t *testing.T, args ...string) string {
	t.Helper()
	var out, log bytes.Buffer
	if code := run(context.Background(), args, &out, &log); code != 0 {
		t.Fatalf("%v: exit %d: %s", args, code, log.String())
	}
	return out.String()
}

func TestProviders(t *testing.T) {
	cfg, src := t.TempDir(), t.TempDir()
	for name, content := range map[string]string{
		"A.jpg":                  "original",
		"cloudphotos-index.json": `{"assets":[{"id":"AA","type":"photo","taken":"2000-12-31T23:00:00+08:00","resources":[{"role":"original","path":"A.jpg","quality":"original"}]}]}`,
	} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	execute(t, "huawei", "scan", "--config-dir", cfg, "--source", src)
	for _, tc := range []struct{ vendor, flag, path string }{{"apple", "--library", testlib.New(t, false)}, {"huawei", "--config-dir", cfg}} {
		t.Run(tc.vendor, func(t *testing.T) {
			invoke := func(op string, args ...string) string {
				argv := append([]string{tc.vendor, op}, args...)
				return execute(t, append(argv, tc.flag, tc.path)...)
			}
			var data struct {
				Count int
				Items []struct{ ID, Name, Type string }
			}
			s := invoke("query", "--only-photos", "--id", "AA", "--from", "2000-01-01", "--before", "2002-01-01", "--json")
			if err := json.Unmarshal([]byte(s), &data); err != nil || data.Count != 1 || len(data.Items) != 1 || data.Items[0].ID != "AA" || data.Items[0].Name == "" || data.Items[0].Type != "photo" {
				t.Fatal(err, s)
			}
			if s := invoke("query", "--count", "--id", "AA"); strings.TrimSpace(s) != "1" {
				t.Fatal(s)
			}
			if s := invoke("uuid", "--id", "AA"); strings.TrimSpace(s) != "AA" {
				t.Fatal(s)
			}
			dest := filepath.Join(t.TempDir(), "out")
			for _, dry := range []bool{true, false} {
				args := []string{dest, "--id", "AA", "--original-only", "--json"}
				if tc.vendor == "apple" {
					args = append(args, "--exportdb")
				}
				if dry {
					args = append(args, "--dry-run")
				}
				s = invoke("export", args...)
				var exp struct {
					Summary struct {
						Written int
						Plan    struct {
							ToWrite int `json:"to_write"`
						}
					}
				}
				if err := json.Unmarshal([]byte(s), &exp); err != nil || exp.Summary.Plan.ToWrite != 1 || dry && exp.Summary.Written != 0 || !dry && exp.Summary.Written != 1 {
					t.Fatal(err, s)
				}
			}
			if s := execute(t, tc.vendor, "verify", dest, "--json"); !json.Valid([]byte(s)) {
				t.Fatal(s)
			}
		})
	}
}

func TestDispatch(t *testing.T) {
	for _, vendor := range []string{"apple", "baidu", "huawei", "oppo", "xiaomi"} {
		if help := execute(t, vendor, "--help"); !strings.Contains(help, "cloudphotos "+vendor) {
			t.Fatal(help)
		}
	}
	if result := execute(t, "completion", "zsh"); !strings.Contains(result, "cloudphotos") {
		t.Fatal(result)
	}
}

func TestRejectInvalidCommandsAndForeignFlags(t *testing.T) {
	for _, args := range [][]string{
		{"query"}, // Parallel queries require a provider selection.
		{"invalid"},
		{"huawei", "invalid"},
		{"apple", "query", "--config-dir", "other"},
		{"huawei", "query", "--library", "other"},
	} {
		var out bytes.Buffer
		if run(context.Background(), args, &out, &out) == 0 {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestSeparateCatalogs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	csv := filepath.Join(home, "places.csv")
	if err := os.WriteFile(csv, []byte("name_zh,name_en,lat,lon\n甲地,Alpha,30,110\n乙地,Beta,31,112\n"), 0600); err != nil {
		t.Fatal(err)
	}
	execute(t, "huawei", "address", "init", csv)
	for _, vendor := range []string{"huawei", "oppo"} {
		dir := t.TempDir()
		coords := `"latitude":30,"longitude":110`
		if vendor == "oppo" {
			coords = `"latitude":31,"longitude":112`
		}
		name := vendor + ".jpg"
		for path, data := range map[string]string{name: "fixture", "cloudphotos-index.json": `{"assets":[{"id":"same","type":"photo",` + coords + `,"path":"` + name + `"}]}`} {
			if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		execute(t, vendor, "scan", "--source", dir)
		if _, err := os.Stat(filepath.Join(home, ".cloudphotos", vendor, "catalog.sqlite")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(home, ".cloudphotos", vendor, "addresses.sqlite")); !os.IsNotExist(err) {
			t.Fatal("unexpected per-provider gazetteer")
		}
	}
	if got := execute(t, "oppo", "query", "--address", "Alpha", "--count"); strings.TrimSpace(got) != "0" {
		t.Fatal(got)
	}
	got := execute(t, "query", "--providers", "oppo,huawei", "--address", "Alpha", "--only-photos", "--json")
	var results map[string]struct {
		Count int
		Items []struct{ Name string }
	}
	if err := json.Unmarshal([]byte(got), &results); err != nil || len(results) != 2 || results["oppo"].Count != 0 || results["huawei"].Count != 1 || results["huawei"].Items[0].Name != "huawei.jpg" {
		t.Fatal(got, err)
	}
}

func TestReadOnlyCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, provider := range []string{"apple", "baidu", "huawei", "oppo", "xiaomi"} {
		for _, op := range []string{"edit", "batch-edit", "timewarp", "add-locations", "sync", "create-album", "delete-album", "add-album"} {
			var out, log bytes.Buffer
			if run(context.Background(), []string{provider, op}, &out, &log) == 0 {
				t.Errorf("%s accepts %s", provider, op)
			}
		}
	}
}
