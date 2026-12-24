package cli

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/internal/clioutput"
	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/filters"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/spf13/cobra"
)

type thumbItem = clioutput.Preview

func (a *App) cmdThumb() *cobra.Command {
	var opts filters.Options
	var large, localOnly bool
	var offset int
	cmd := &cobra.Command{Use: "thumb", Aliases: []string{"some", "thumbnail"}, Short: "Browse thumbnails or larger previews after checking for cloud updates", Args: cobra.NoArgs}
	a.addFilterFlags(cmd, &opts)
	cmd.Flags().BoolVar(&localOnly, "local-only", false, "Read cached previews only, without network access")
	cmd.Flags().BoolVar(&large, "large", false, "Fetch the 1920-pixel preview for selected IDs")
	cmd.Flags().IntVar(&offset, "offset", 0, "Skip this many filtered items")
	cmd.Flags().Lookup("limit").DefValue = "12"
	cmd.Flags().Lookup("limit").Usage = "Number of previews per page (1-100)"
	opts.Limit = 12
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		format, err := a.OutputFormat(false)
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
		c, b, snap, err := a.loadSnapshot(cmd)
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
		items, err := a.previewPage(cmd.Context(), c, b, assets, snap.Scan.ID, kind, localOnly)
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
			if err = a.WriteJSON(clioutput.Previews(items, kind, offset, total, failed)); err != nil {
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

func (a *App) previewPage(ctx context.Context, c *catalog.Catalog, b *catalog.Binding, assets []*model.Asset, scan int64, kind string, localOnly bool) ([]thumbItem, error) {
	cache := filepath.Join(c.Dir, "cache")
	dir := filepath.Join(c.Dir, "thumbnail")
	if kind == "large" {
		dir = filepath.Join(cache, "large")
	}
	items := make([]thumbItem, len(assets))
	var pending []int
	for i, asset := range assets {
		item := &items[i]
		*item = thumbItem{ID: asset.ID, Name: asset.Name, Taken: asset.TakenLocal, Type: asset.Type, Source: string(a.Provider)}
		r := asset.Primary()
		if r == nil || asset.Missing {
			item.Error = "no current resource"
			continue
		}
		// Hash the account and ID only to make a filesystem-safe cache name.
		identity := r.SourceKey + "\x00" + asset.ID
		item.Path = previewPath(dir, identity)
		if cachedJPEG(item.Path) {
			item.Cached = true
			continue
		}
		// Keep previews created before ID-based caching available offline.
		version := cmp.Or(r.SHA256, r.Version, fmt.Sprint("scan-", scan))
		legacy := previewPath(dir, identity+"\x00"+version)
		if cachedJPEG(legacy) {
			item.Path, item.Cached = legacy, true
			continue
		}
		if localOnly {
			item.Path = ""
			item.Error = "no cached preview"
			continue
		}
		pending = append(pending, i)
	}
	if len(pending) == 0 {
		return items, nil
	}
	client, _, cleanup, err := a.OpenGallery(ctx, b, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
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
		previews, err := client.Previews(ctx, rs, kind == "large")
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
			if err = cloud.SavePreview(cache, item.Path, previews[j].Data); err != nil {
				return nil, err
			}
		}
	}
	return items, nil
}

func previewPath(dir, identity string) string {
	return filepath.Join(dir, fmt.Sprintf("%x.jpg", sha256.Sum256([]byte(identity))))
}

func cachedJPEG(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = jpeg.Decode(f)
	return err == nil
}
