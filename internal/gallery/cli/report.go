package cli

import (
	"fmt"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/filters"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/planner"
	"github.com/spf13/cobra"
)

func (a *App) cmdUUID() *cobra.Command {
	var opts filters.Options
	var filename bool
	cmd := &cobra.Command{Use: "uuid", Short: "Print matching asset IDs, one per line", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, res, err := a.selected(cmd, opts, true)
			if err != nil {
				return err
			}
			for _, asset := range res.Assets {
				if filename {
					fmt.Fprintf(a.Out, "%s\t%s\n", asset.ID, asset.Name)
				} else {
					fmt.Fprintln(a.Out, asset.ID)
				}
			}
			return nil
		}}
	a.addFilterFlags(cmd, &opts)
	cmd.Flags().BoolVarP(&filename, "filename", "f", false, "Include filename after ID")
	return cmd
}

func compileText(patterns []string) ([]*planner.Template, error) {
	var result []*planner.Template
	for _, pattern := range patterns {
		t, err := planner.ParseText(pattern)
		if err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, nil
}

func (a *App) reportPhotos(assets []*model.Asset, mode string, names, patterns []string) error {
	ts, err := compileText(patterns)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || name == "" {
			return apperr.Usagef("duplicate or empty field %q", name)
		}
		seen[name] = true
	}
	if mode != "json" && mode != "jsonl" {
		return writeRows(a, "csv", names, assets, func(asset *model.Asset) []string {
			fields := make([]string, len(ts))
			for i, t := range ts {
				fields[i] = t.Text(asset)
			}
			return fields
		})
	}
	rows := make([]map[string]string, len(assets))
	for j, asset := range assets {
		row := map[string]string{}
		for i, t := range ts {
			row[names[i]] = t.Text(asset)
		}
		rows[j] = row
	}
	if mode == "jsonl" {
		return writeJSONL(a, rows)
	}
	return a.WriteJSON(rows)
}

func display[T any](value *T, missing string) string {
	if value == nil {
		return missing
	}
	return fmt.Sprint(*value)
}
