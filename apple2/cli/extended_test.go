package cli

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestPortableCLI(t *testing.T) {
	lib := testlib.New(t, false)
	work := t.TempDir()
	snap := filepath.Join(work, "Saved #1.sqlite")
	config := filepath.Join(work, "filter.json")
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"", []string{"snap", snap, "-l", lib}},
		{"[]", []string{"diff", lib, snap, "--json"}},
		{"Spring", []string{"grep", "-i", "spring", "-l", snap}},
		{"", []string{"query", "--favorite", "--save-config", config, "--config-only"}},
		{"AA", []string{"query", "--load-config", config, "-l", lib}},
		{"DD", []string{"query", "--deleted-only", "-l", lib}},
		{"BB", []string{"query", "--not-favorite", "--newest-first", "--year", "2001", "-l", lib}},
		{"AA", []string{"query", "--query-eval", "favorite && width > 10", "--regex", "Spr.*", "-l", lib}},
		{"20001231-Sp_ing", []string{"template", "{created.strftime(%Y%m%d)}-{title|replace(r,_)}", "--limit", "1", "-l", lib}},
		{"install", []string{"update", "--dry-run"}},
		{"plain", []string{"theme", "list"}},
	} {
		var b bytes.Buffer
		if err := Run(tc.args, &b, io.Discard); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Errorf("%v: %v, %s", tc.args, err, b.String())
		}
	}
}
