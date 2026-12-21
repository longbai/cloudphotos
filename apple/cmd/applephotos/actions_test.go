package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple/mac"
	"github.com/longbai/cloudphotos/apple/testlib"
)

const testID = "3DD2C897-F19E-4CA6-8C22-B027D5A71907"

func TestActionPlan(t *testing.T) {
	var got mac.Request
	fake := func(r mac.Request) ([]string, error) { got = r; return r.IDs, nil }
	if err := action([]string{"batch-edit", "--uuid", strings.ToLower(testID), "--title", "a 'quoted' 标题", "--description=", "--favorite=false", "--keyword", "one", "--keyword", "two", "--location=31.2,121.5", "--add-to-album", "Test"}, io.Discard, fake); err != nil {
		t.Fatal(err)
	}
	if got.IDs[0] != testID || *got.Favorite || *got.Title != "a 'quoted' 标题" || *got.Description != "" || len(*got.Keywords) != 2 || got.Location[1] != 121.5 || got.Album != "Test" {
		t.Fatal(got)
	}
	for _, cmd := range []string{
		"timewarp " + testID + " --shift=-1h30m",
		"timewarp " + testID + " --date 2024-03-01T17:00:00+08:00",
		"add-locations " + testID + " --location=-33.42,151.2",
		"show " + testID,
		"batch-edit " + testID + " --title=New",
		"import actions_test.go --add-to-album A",
	} {
		var b bytes.Buffer
		err := action(append(strings.Fields(cmd), "--dry-run"), &b, nil)
		if err != nil || !json.Valid(b.Bytes()) {
			t.Errorf("%s: %v %s", cmd, err, b.String())
		}
	}
	for _, cmd := range []string{"batch-edit --title test", "timewarp " + testID, "add-locations " + testID + " --location=NaN,1", "batch-edit bad --favorite", "batch-edit " + testID + " " + testID + " --title test", "import .", "show", "batch-edit " + testID + " --library x --favorite"} {
		if action(strings.Fields(cmd), io.Discard, nil) == nil {
			t.Error(cmd)
		}
	}
}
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
		{[]string{"places", "-l", left, "--json"}, "{}"},
	} {
		var b bytes.Buffer
		if err := Run(tc.args, &b, io.Discard); err != nil || !strings.Contains(b.String(), tc.want) {
			t.Error(tc.args, err, b.String())
		}
	}
}

func TestSyncPlan(t *testing.T) {
	root := testlib.New(t, false)
	db, err := sql.Open("sqlite", filepath.Join(root, "database", "Photos.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE ZASSET SET ZUUID=? WHERE Z_PK=1", testID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	args := []string{"--library", root, "--uuid", testID, "--fields", "title,description,favorite,keywords,albums,date"}
	var b bytes.Buffer
	if err := syncMetadata(append(args, "--dry-run"), &b, nil); err != nil {
		t.Fatal(err)
	}
	var plan []mac.Request
	if err := json.Unmarshal(b.Bytes(), &plan); err != nil || len(plan) != 1 || *plan[0].Title != "Spring" || plan[0].Albums[0] != "旅行" || !(*plan[0].Favorite) {
		t.Fatal(err, b.String())
	}
	if syncMetadata(append(args, "--uuid", "11111111-2222-3333-4444-555555555555"), io.Discard, nil) == nil {
		t.Fatal("missing UUID accepted")
	}
	called := 0
	if err := syncMetadata(args, io.Discard, func(r mac.Request) ([]string, error) { called++; return r.IDs, nil }); err != nil || called != 1 {
		t.Fatal(err, called)
	}
}
