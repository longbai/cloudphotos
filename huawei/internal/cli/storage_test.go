package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/storage"
)

func TestProviderLayout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	app := App{}
	NewRoot(&app)
	dir, err := app.ConfigPath()
	if err != nil || dir != filepath.Join(home, ".cloudphotos", "huawei") {
		t.Fatal(dir, err)
	}
	other, err := storage.Baidu.Dir()
	if err != nil || other != filepath.Join(home, ".cloudphotos", "baidu") {
		t.Fatal(other, err)
	}
	if db, err := gps2city.DefaultPath(); err != nil || db != filepath.Join(home, ".cloudphotos", "addresses.sqlite") {
		t.Fatal(db, err)
	}
	for _, profile := range []string{"default", "second"} {
		c, err := catalog.Open(dir, profile, true)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if err := auth.Save(dir, profile, &auth.Session{Cookie: "session=" + profile, CSRFToken: "csrf"}); err != nil {
			t.Fatal(err)
		}
		want := dir
		if profile != "default" {
			want = filepath.Join(dir, "profiles", profile)
		}
		for _, file := range []string{"catalog.sqlite", "session.json"} {
			if info, err := os.Stat(filepath.Join(want, file)); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
				t.Fatal("missing or insecure", file, err)
			}
		}
		names, err := catalog.ListProfiles(dir)
		if err != nil || !slices.Contains(names, profile) {
			t.Fatal(names, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".huaweicloud")); !os.IsNotExist(err) {
		t.Fatal("unexpected cookie copy")
	}
	if _, err := auth.Load(other, "default"); err == nil {
		t.Fatal("shared session across providers")
	}
}
