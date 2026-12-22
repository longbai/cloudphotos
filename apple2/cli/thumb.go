package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/longbai/cloudphotos/internal/clioutput"
	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/storage"
)

type thumbItem = clioutput.Preview

type previewFunc func(string, bool) ([]byte, error)

func thumbnails(root, db string, o options, offset int, large, localOnly bool, fetch previewFunc, out io.Writer) error {
	limit := o.Limit
	o.Limit = 0
	total := 0
	page := make([]photos.Asset, 0, limit)
	err := photos.Walk(root, db, o.Filter, func(a photos.Asset) error {
		if total >= offset && len(page) < limit {
			page = append(page, a)
		}
		total++
		return nil
	})
	if err != nil {
		return err
	}
	lib, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer lib.Close()
	kind := "thumb"
	if large {
		kind = "large"
	}
	items := make([]thumbItem, 0, len(page))
	failed := 0
	for _, a := range page {
		item := thumbItem{ID: a.UUID, Name: a.Filename, Type: "photo"}
		if !a.Date.IsZero() {
			item.Taken = a.Date.Format(time.RFC3339)
		}
		if a.Movie {
			item.Type = "video"
		}
		if p := photos.LocalPreview(lib, a.UUID, large); p != "" {
			item.Path, item.Source, item.Cached = p, "library", true
		} else {
			path, cached, err := cachedPreview(db, a, large, localOnly, fetch)
			if err != nil {
				item.Error = err.Error()
				failed++
			} else {
				item.Path, item.Source, item.Cached = path, "photokit", cached
			}
		}
		items = append(items, item)
	}
	if o.json {
		err = json.NewEncoder(out).Encode(clioutput.Previews(items, kind, offset, total, failed))
		if err != nil {
			return err
		}
	} else {
		for _, item := range items {
			if _, err := fmt.Fprintf(out, "%s\t%s\t%s\t%s%s\n", item.ID, item.Type, item.Name, item.Path, item.Error); err != nil {
				return err
			}
		}
	}
	if failed > 0 {
		return apperr.New(apperr.Partial, "%d previews unavailable", failed)
	}
	return nil
}

func cachedPreview(db string, a photos.Asset, large, localOnly bool, fetch previewFunc) (string, bool, error) {
	home, err := storage.Apple2.Dir()
	if err != nil {
		return "", false, err
	}
	dir := filepath.Join(home, "thumbnail")
	if large {
		dir = filepath.Join(home, "cache", "large")
	}
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%t\x00%d", db, a.UUID, a.CloudID, a.Edited, a.Orientation)
	path := filepath.Join(dir, fmt.Sprintf("%x.png", sha256.Sum256([]byte(key))))
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() {
		if f, err := os.Open(path); err == nil {
			_, err = png.DecodeConfig(f)
			f.Close()
			if err == nil {
				return path, true, nil
			}
		}
	}
	if localOnly {
		return "", false, errors.New("no cached preview")
	}
	data, err := fetch(a.UUID, large)
	if err != nil {
		return "", false, err
	}
	if _, err = png.DecodeConfig(bytes.NewReader(data)); err != nil {
		return "", false, fmt.Errorf("invalid PhotoKit preview: %w", err)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", false, err
	}
	if err := cloud.SavePreview(dir, path, data); err != nil {
		return "", false, err
	}
	return path, false, nil
}

func photoKitPreview(client cloud.Client) previewFunc {
	return func(id string, large bool) ([]byte, error) {
		items, err := client.Previews(context.Background(), []model.Resource{{Locator: id}}, large)
		if err != nil {
			return nil, err
		}
		return items[0].Data, items[0].Err
	}
}
