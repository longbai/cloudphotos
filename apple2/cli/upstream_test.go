package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Optional regression suite against a local checkout of RhetTbull/osxphotos.
func TestUpstream(t *testing.T) {
	dir := os.Getenv("OSXPHOTOS_TESTS")
	if dir == "" {
		t.Skip("set OSXPHOTOS_TESTS to the upstream tests directory")
	}
	for version, total := range map[string]int{"10.15.7": 26, "12.0.1": 13, "13.0.0": 13, "15.4.1": 13} {
		t.Run(version, func(t *testing.T) {
			db := filepath.Join(dir, "Test-"+version+".photoslibrary", "database", "Photos.sqlite")
			var all bytes.Buffer
			if err := Run([]string{"query", "--json", "-l", db}, &all, io.Discard); err != nil {
				t.Fatal(err)
			}
			var result struct{ Items []map[string]any }
			if err := json.Unmarshal(all.Bytes(), &result); err != nil || len(result.Items) != total {
				t.Fatal(err, len(result.Items))
			}
			for _, tc := range []struct {
				args []string
				key  string
				want int
			}{
				{[]string{"info"}, "total", total},
				{[]string{"persons"}, "Katie", 3},
				{[]string{"info", "--keyword", "Kids"}, "total", 3},
			} {
				var b bytes.Buffer
				if err := Run(append(tc.args, "--json", "--library", db), &b, io.Discard); err != nil {
					t.Fatal(err)
				}
				var counts map[string]int
				if tc.args[0] == "persons" {
					var page struct {
						Items []struct {
							Value string
							Count int
						}
					}
					if err := json.Unmarshal(b.Bytes(), &page); err != nil {
						t.Fatal(err)
					}
					counts = make(map[string]int)
					for _, item := range page.Items {
						counts[item.Value] = item.Count
					}
				} else if err := json.Unmarshal(b.Bytes(), &counts); err != nil {
					t.Fatal(err)
				}
				if counts[tc.key] != tc.want {
					t.Errorf("%v: got %s, expected %s=%d", tc.args, b.String(), tc.key, tc.want)
				}
			}
		})
	}
}
