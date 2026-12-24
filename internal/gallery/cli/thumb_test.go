package cli

import (
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

func TestPreviewIdentity(t *testing.T) {
	c := &catalog.Catalog{Dir: t.TempDir()}
	dir := filepath.Join(c.Dir, "thumbnail")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(key string) {
		t.Helper()
		f, err := os.Create(previewPath(dir, key))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 4, 4)), nil); err != nil {
			t.Fatal(err)
		}
	}
	write("account\x00id")
	write("account\x00legacy\x00digest")
	asset := func(account, id string) *model.Asset {
		return &model.Asset{ID: id, Resources: []model.Resource{{SourceKey: account, Locator: "new-album/" + id, SHA256: "digest"}}}
	}
	assets := []*model.Asset{asset("account", "id"), asset("account", "legacy"), asset("account", "other"), asset("other", "id")}
	items, err := (&App{}).previewPage(t.Context(), c, nil, assets, 7, "thumb", true)
	if err != nil {
		t.Fatal(err)
	}
	for i, item := range items {
		if item.Cached != (i < 2) {
			t.Errorf("preview %d cached=%t", i, item.Cached)
		}
	}
}
