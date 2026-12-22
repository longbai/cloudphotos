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
		"A.jpg":                   "original",
		"huaweiphotos-index.json": `{"assets":[{"id":"AA","type":"photo","taken":"2000-12-31T23:00:00+08:00","resources":[{"role":"original","path":"A.jpg","quality":"original"}]}]}`,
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
	for _, vendor := range []string{"apple", "huawei", "oppo"} {
		if help := execute(t, vendor, "--help"); !strings.Contains(help, "cloudphotos "+vendor) {
			t.Fatal(help)
		}
	}
	if result := execute(t, "completion", "zsh"); !strings.Contains(result, "cloudphotos") {
		t.Fatal(result)
	}
	for _, args := range [][]string{{"query"}, {"applephotos"}, {"invalid"}, {"huawei", "invalid"}, {"apple", "import"}, {"oppo", "edit"}, {"oppo", "scan", "--gps-only", "--skip-gps"}, {"apple", "query", "--config-dir", "other"}, {"huawei", "query", "--library", "other"}} {
		var out bytes.Buffer
		if run(context.Background(), args, &out, &out) == 0 {
			t.Errorf("accepted %v", args)
		}
	}
}
