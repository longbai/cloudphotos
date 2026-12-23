package cli

import (
	"bytes"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
	"github.com/longbai/cloudphotos/internal/version"
)

func TestFileCommands(t *testing.T) {
	root := testlib.New(t, false)
	db, err := sql.Open("sqlite", filepath.Join(root, "database", "Photos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE Z_METADATA(Z_UUID,Z_VERSION);INSERT INTO Z_METADATA VALUES('LIB',1);`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE ZASSET SET ZUUID=? WHERE Z_PK=1", testID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	dest := t.TempDir()

	for _, tc := range []struct {
		want string
		args []string
	}{
		{"a,b.jpg", []string{"export", dest, "-l", root, "--exportdb", "--sidecar", "json", "--update"}},
		{"ok", []string{"exportdb", "verify", dest}},
		{"sha256", []string{"exportdb", "list", dest, "--json"}},

		{"LIB", []string{"dbversion", "-l", root, "--json"}},
		{"ZASSET", []string{"dbversion", "-l", root}},
		{"2000/Spring", []string{"template", "{created.year}/{title,{original_name}}", "-l", root, "--favorite"}},
		{"[]", []string{"orphans", "-l", root, "--json"}},
		{`"items":[]`, []string{"labels", "--json", "-l", root}},
		{"a,b.jpg", []string{"query", "--name", "a,b", "--max-size", "2GB", "-l", root}},
		{"cloudphotos " + version.Current, []string{"version"}},
		{"cloudphotos " + version.Current, []string{"--version"}},
		{"cloudphotos " + version.Current, []string{"about"}},
		{"osxphotos", []string{"about"}},
	} {
		var b bytes.Buffer
		if err := Run(tc.args, &b, io.Discard); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Errorf("%v: %v, %s", tc.args, err, b.String())
		}
	}

}

func TestHelpAndErrors(t *testing.T) {
	for _, cmd := range []string{"show", "smart-albums", "shared-albums", "compare", "dbversion", "exportdb", "export"} {
		var b bytes.Buffer
		if err := Run([]string{"help", cmd}, &b, io.Discard); err != nil || b.Len() == 0 {
			t.Error(cmd, err)
		}
	}
	for _, cmd := range []string{"sync", "push-exif", "push-exif --uuid invalid -l missing", "exiftool", "exportdb invalid DEST", "compare", "dbversion positional", "query --skip-raw", "query --min-size 5MB --max-size 1MB", "query --max-size invalid", "inspect --uuid abc", "query --unknown", "template", "import --library bad", "smart-albums extra"} {
		if Run(strings.Fields(cmd), io.Discard, io.Discard) == nil {
			t.Error(cmd)
		}
	}
}

func TestOriginalOnly(t *testing.T) {
	root := testlib.New(t, false)
	dest := t.TempDir()
	args := []string{"export", dest, "-l", root, "--only-photos", "--favorite", "--original-only", "--download-missing"}
	for _, flag := range []string{"--exiftool", "--skip-original", "--export-as-hardlink"} {
		if err := Run(append(args, flag), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "--original-only") {
			t.Errorf("%s: %v", flag, err)
		}
	}
	if err := Run(args, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "a,b.jpg"))
	if err != nil || string(b) != "original" {
		t.Fatal(err, string(b))
	}
}

func TestConversionFlagsRemoved(t *testing.T) {
	for _, flag := range []string{"--convert-to-jpeg", "--jpeg-quality", "--jpeg-ext", "--thumbnail", "--preview", "--preview-if-missing", "--fix-orientation"} {
		err := Run([]string{"export", t.TempDir(), flag, "--dry-run"}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unknown flag") {
			t.Errorf("%s: %v", flag, err)
		}
	}
}
