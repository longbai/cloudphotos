package cli

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/huawei/internal/catalog"
	"github.com/longbai/cloudphotos/huawei/internal/filters"
	"github.com/longbai/cloudphotos/huawei/internal/model"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/spf13/cobra"
)

type thumbItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Taken  string `json:"taken_local,omitempty"`
	Path   string `json:"path,omitempty"`
	Cached bool   `json:"cached"`
	Error  string `json:"error,omitempty"`
}

func (a *App) cmdThumb() *cobra.Command {
	var opts filters.Options
	var large bool
	var offset int
	cmd := &cobra.Command{Use: "thumb", Aliases: []string{"some", "thumbnail"}, Short: "Browse cached cloud thumbnails or larger previews without fetching originals", Args: cobra.NoArgs}
	a.addFilterFlags(cmd, &opts)
	cmd.Flags().BoolVar(&large, "large", false, "Fetch the 1920-pixel preview for selected IDs")
	cmd.Flags().IntVar(&offset, "offset", 0, "Skip this many filtered items")
	cmd.Flags().Lookup("limit").DefValue = "12"
	cmd.Flags().Lookup("limit").Usage = "Number of previews per page (1-100)"
	opts.Limit = 12
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		format, err := a.format(false)
		if err != nil {
			return err
		}
		limit := opts.Limit
		if limit < 1 || limit > 100 || offset < 0 {
			return apperr.Usagef("expected --limit 1-100 and non-negative --offset")
		}
		if large && len(opts.IDs) == 0 && !opts.RequireID {
			return apperr.Usagef("--large requires --id, --uuid or --uuid-from-file")
		}
		c, b, snap, err := a.loadSnapshot()
		if err != nil {
			return err
		}
		defer c.Close()
		if b == nil || b.Kind != catalog.KindCloud {
			return apperr.Usagef("thumb requires a cloud profile")
		}
		opts.Limit = 0
		res, err := filters.Apply(snap, opts)
		if err != nil {
			return err
		}
		for _, note := range res.Notes {
			fmt.Fprintln(a.Err, "note:", note)
		}
		total := len(res.Assets)
		start := min(offset, total)
		assets := res.Assets[start:min(start+limit, total)]
		kind := "thumb"
		if large {
			kind = "large"
		}
		items, err := a.previewPage(cmd.Context(), c, b, assets, snap.Scan.ID, kind)
		if err != nil {
			return err
		}
		failed := 0
		for _, item := range items {
			if item.Error != "" {
				failed++
			}
		}
		if format == "json" {
			if err = a.writeJSON(map[string]any{"schema_version": model.SchemaVersion, "quality": model.QualityPreview, "size": kind, "offset": offset, "total": total, "count": len(items), "failed": failed, "items": items}); err != nil {
				return err
			}
		} else {
			w := a.newTabWriter()
			fmt.Fprintln(w, "ID\tTYPE\tNAME\tPREVIEW")
			for _, item := range items {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s%s\n", item.ID, item.Type, item.Name, item.Path, item.Error)
			}
			if err = w.Flush(); err != nil {
				return err
			}
			fmt.Fprintf(a.Err, "%d of %d items (offset %d)\n", len(items), total, offset)
		}
		if failed > 0 {
			return apperr.New(apperr.Partial, "%d previews unavailable", failed)
		}
		return nil
	}
	return cmd
}

func (a *App) previewPage(ctx context.Context, c *catalog.Catalog, b *catalog.Binding, assets []*model.Asset, scan int64, kind string) ([]thumbItem, error) {
	cache := filepath.Join(c.Dir, "cache")
	dir := filepath.Join(c.Dir, "thumbnail")
	if kind == "large" {
		dir = filepath.Join(cache, "large")
	}
	items := make([]thumbItem, len(assets))
	var pending []int
	for i, asset := range assets {
		item := &items[i]
		*item = thumbItem{ID: asset.ID, Name: asset.Name, Taken: asset.TakenLocal, Type: asset.Type}
		r := asset.Primary()
		if r == nil || asset.Missing {
			item.Error = "no current resource"
			continue
		}
		version := r.SHA256
		if version == "" {
			version = r.Version
		}
		if version == "" {
			version = fmt.Sprint("scan-", scan)
		}
		key := sha256.Sum256([]byte(r.SourceKey + "\x00" + asset.ID + "\x00" + version))
		item.Path = filepath.Join(dir, fmt.Sprintf("%x.jpg", key))
		if f, err := os.Open(item.Path); err == nil {
			_, err = jpeg.Decode(f)
			f.Close()
			if err == nil {
				item.Cached = true
				continue
			}
		}
		pending = append(pending, i)
	}
	if len(pending) == 0 {
		return items, nil
	}
	cfg, err := a.configDir()
	if err != nil {
		return nil, err
	}
	sess, err := auth.Load(cfg, a.Profile)
	if err != nil {
		return nil, err
	}
	if len(b.Paths) == 0 || b.Paths[0] != auth.AccountHash(sess.AccountID) {
		return nil, apperr.Usagef("cloud account differs from profile")
	}
	cloud := source.NewCloud(*sess, a.HTTPClient)
	defer cloud.Close()
	defer a.persistSession(cfg, *sess, cloud)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(cache, 0700); err != nil {
		return nil, err
	}
	for len(pending) > 0 {
		batch := pending[:min(12, len(pending))]
		pending = pending[len(batch):]
		rs := make([]model.Resource, len(batch))
		for j, i := range batch {
			rs[j] = *assets[i].Primary()
		}
		previews, err := cloud.Previews(ctx, rs, kind == "large")
		if err != nil {
			return nil, err
		}
		for j, i := range batch {
			item := &items[i]
			if previews[j].Err != nil {
				item.Error = previews[j].Err.Error()
				item.Path = ""
				continue
			}
			if err = savePreview(cache, item.Path, previews[j].JPEG); err != nil {
				return nil, err
			}
		}
	}
	return items, nil
}

func savePreview(cache, path string, data []byte) error {
	f, err := os.CreateTemp(cache, ".preview-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
