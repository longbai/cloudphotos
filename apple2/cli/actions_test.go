package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
)

const testID = "3DD2C897-F19E-4CA6-8C22-B027D5A71907"

func TestAudit(t *testing.T) {
	left, right := testlib.New(t, false), testlib.New(t, true)
	if err := os.WriteFile(filepath.Join(left, "originals/A/extra.jpg"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"compare", left, right, "--json"}, "[]"},
		{[]string{"orphans", "-l", left}, "extra.jpg"},
		{[]string{"query", "--title", "Spring", "--json", "-l", left}, `"uuid":"AA"`},
		{[]string{"query", "--min-size", "1MB", "--json", "-l", left}, "[]"},
		{[]string{"places", "-l", left, "--json"}, `"items":[]`},
	} {
		var b bytes.Buffer
		if err := Run(tc.args, &b, io.Discard); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Error(tc.args, err, b.String())
		}
	}
}

func TestReadOnlyCommands(t *testing.T) {
	for _, cmd := range []string{"import", "batch-edit", "timewarp", "add-locations", "sync", "push-exif", "exiftool"} {
		if strings.Contains(" "+Commands+" ", " "+cmd+" ") {
			t.Errorf("completion contains %s", cmd)
		}
		if err := Run([]string{cmd}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "unknown command") {
			t.Errorf("%s: %v", cmd, err)
		}
	}
	for _, target := range [][]string{{testID}, {"--album", "Trip/2026"}, {"--folder", "Trip"}} {
		var out bytes.Buffer
		if err := Run(append([]string{"show", "--dry-run"}, target...), &out, io.Discard); err != nil || !strings.Contains(out.String(), `"action":"show"`) {
			t.Error(err, out.String())
		}
	}
}
