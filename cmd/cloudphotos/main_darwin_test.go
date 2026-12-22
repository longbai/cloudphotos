//go:build darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestNativeApple2Provider(t *testing.T) {
	lib := testlib.New(t, false)
	invoke := func(op string, args ...string) string {
		argv := append([]string{"apple2", op}, args...)
		return execute(t, append(argv, "--library", lib)...)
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
		args := []string{dest, "--id", "AA", "--original-only", "--exportdb", "--json"}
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
	if s := execute(t, "apple2", "verify", dest, "--json"); !json.Valid([]byte(s)) {
		t.Fatal(s)
	}
	var out bytes.Buffer
	if run(context.Background(), []string{"apple2", "query", "--config-dir", "other"}, &out, &out) == 0 {
		t.Error("apple2 accepted --config-dir")
	}
}
