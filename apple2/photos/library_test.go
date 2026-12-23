package photos

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/longbai/cloudphotos/apple2/testlib"
)

func TestWalk(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		root, path, err := Resolve(testlib.New(t, legacy))
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			f    Filter
			want string
		}{
			{Filter{}, "AABB"}, {Filter{Hidden: true}, "AABBCC"}, {Filter{Movies: true}, "BB"},
			{Filter{Missing: true}, "BB"}, {Filter{Photos: true, Favorite: true}, "AA"},
			{Filter{Limit: 1}, "AA"}, {Filter{UUID: []string{"bb"}}, "BB"},
			{Filter{From: "2001-01-01"}, "BB"}, {Filter{Album: []string{"Trash"}}, ""},
			{Filter{Person: []string{"sam"}, Keyword: []string{"no", "kids"}, Album: []string{"旅行"}, Filename: "B.J", To: "2000-12-31"}, "AA"},
		} {
			got := ""
			err := Walk(root, path, tc.f, func(a Asset) error {
				got += a.UUID
				if a.UUID == "AA" && (a.Missing || !reflect.DeepEqual(a.Persons, []string{"Sam"}) || a.Date.Hour() != 23 || a.Width != 640 || a.Title != "Spring") {
					t.Errorf("%+v", a)
				}
				if a.UUID == "CC" && (!a.Missing || a.Path != "") {
					t.Errorf("external: %+v", a)
				}
				return nil
			})
			if err != nil || got != tc.want {
				t.Fatalf("legacy=%v filter=%+v: %s want %s, %v", legacy, tc.f, got, tc.want, err)
			}
		}
		stop := errors.New("stop")
		if !errors.Is(Walk(root, path, Filter{}, func(Asset) error { return stop }), stop) {
			t.Fatal("lost callback error")
		}
	}
}

func TestDiscovery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if _, _, err := Resolve(""); err == nil {
		t.Fatal("missing Pictures")
	}
	for _, n := range []string{"One", "Two"} {
		p := filepath.Join(home, "Pictures", n+".photoslibrary", "database")
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "Photos.sqlite"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		root, path, err := Resolve("")
		if n == "One" {
			if err != nil || filepath.Base(root) != "One.photoslibrary" {
				t.Fatal(root, err)
			}
			if Walk(root, path, Filter{}, nil) == nil {
				t.Fatal("accepted invalid schema")
			}
		} else if err == nil {
			t.Fatal("ambiguous library")
		}
	}
}
