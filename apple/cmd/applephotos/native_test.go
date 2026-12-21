package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/testlib"
)

func nativeFixture(t *testing.T) string {
	t.Helper()
	root := testlib.New(t, false)
	db, err := sql.Open("sqlite", filepath.Join(root, "database", "Photos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE ZASSET SET ZUUID=? WHERE Z_PK=1", testID); err != nil {
		t.Fatal(err)
	}
	return root
}
func TestNativePlans(t *testing.T) {
	root := nativeFixture(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"batch-edit", "--query-eval", "favorite", "--title", "{title} / {uuid}", "--template", "-l", root}, "Spring / " + testID},
		{[]string{"timewarp", testID, "--date-added-from-photo", "-l", root}, "date_added"},
		{[]string{"timewarp", testID, "--date-added", "2022-05-04T06:07:08Z", "-l", root}, "2022-05-04T06:07:08Z"},
		{[]string{"show", "--album", "parent/child"}, `"folders":["parent","child"]`},
		{[]string{"timewarp", testID, "--timezone", "Asia/Shanghai", "--native-timezone", "-l", root}, `"timezone":"Asia/Shanghai"`},
		{[]string{"timewarp", testID, "--match-time", "12:34:56", "-l", root}, ":34:56Z"},
		{[]string{"timewarp", testID, "--push-exif", "-l", root}, "a.jpeg"},
		{[]string{"add-locations", "--selected", "--location", "1,2"}, testID},
	} {
		var b bytes.Buffer
		if err := action(append(tc.args, "--dry-run"), &b, func(r mac.Request) ([]string, error) {
			if r.Action != "inspect" {
				t.Fatal("unexpected mutation")
			}
			return []string{testID}, nil
		}); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Errorf("%v %v %s", tc.args, err, b.String())
		}
	}
}
func TestUndoRollback(t *testing.T) {
	root := nativeFixture(t)
	file := filepath.Join(t.TempDir(), "undo.json")
	var calls []mac.Request
	err := action([]string{"batch-edit", testID, "--date", "2022-01-01T12:00:00Z", "--location", "10,11", "--save-undo", file, "-l", root}, io.Discard, func(r mac.Request) ([]string, error) {
		calls = append(calls, r)
		if len(calls) == 1 {
			return nil, io.ErrClosedPipe
		}
		return r.IDs, nil
	})
	if !errors.Is(err, io.ErrClosedPipe) || len(calls) != 2 || calls[1].Date == "" || calls[1].Date == calls[0].Date || calls[1].Database == "" || (!calls[1].ClearLocation && calls[1].Location == nil) {
		t.Fatal(err, calls)
	}
}
func TestExchange(t *testing.T) {
	root := nativeFixture(t)
	file := filepath.Join(t.TempDir(), "metadata.json")
	if err := syncMetadata([]string{"-l", root, "--uuid", testID, "--fields", "title,albums", "--export", file}, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || bytes.Contains(data, []byte(root)) {
		t.Fatal(err, string(data))
	}
	var b bytes.Buffer
	if err := syncMetadata([]string{"--import", file, "--target", root, "--album-hierarchy", "--dry-run"}, &b, nil); err != nil {
		t.Fatal(err)
	}
	var plan []mac.Request
	if err := json.Unmarshal(b.Bytes(), &plan); err != nil || len(plan) != 1 || plan[0].Database == "" || *plan[0].Title != "Spring" {
		t.Fatal(err, b.String())
	}
}
func TestWatch(t *testing.T) {
	count, seen := 0, 0
	err := watchSelection("db", time.Millisecond, func(mac.Request) ([]string, error) {
		count++
		if count < 3 {
			return []string{"A"}, nil
		}
		return nil, nil
	}, func(ids []string) error {
		seen++
		if len(ids) == 0 {
			return io.EOF
		}
		return nil
	})
	if !errors.Is(err, io.EOF) || seen != 2 {
		t.Fatal(seen, err)
	}
}

func TestEXIFOffset(t *testing.T) {
	data := []byte(`[{"DateTimeOriginal":"2023:04:05 16:07:08","OffsetTimeOriginal":"+08:00"}]`)
	for _, override := range []bool{true, false} {
		d, err := exifDate(data, time.UTC, override)
		if err != nil || override && d.UTC().Hour() != 16 || !override && d.UTC().Hour() != 8 {
			t.Fatal(d, err)
		}
	}
}
func TestBrowse(t *testing.T) {
	var shown []string
	err := browseSelection(strings.NewReader("n\np\nq\n"), io.Discard, "", func(mac.Request) ([]string, error) { return []string{"A", "B"}, nil }, func(ids []string) error { shown = append(shown, ids...); return nil })
	if err != nil || strings.Join(shown, "") != "ABA" {
		t.Fatal(err, shown)
	}
}

func TestIndependentPreflight(t *testing.T) {
	var b bytes.Buffer
	err := reportPreflight(&b, "db", true, func(string) error { return os.ErrPermission }, func(string) error { return nil }, func() error { return io.ErrClosedPipe })
	if !errors.Is(err, os.ErrPermission) || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	var fields map[string]any
	if json.Unmarshal(b.Bytes(), &fields) != nil || fields["active"] != true || fields["database_readable"] != false || fields["photokit_ready"] != false {
		t.Fatal(b.String())
	}
}
