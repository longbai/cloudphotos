package cli

import (
	"fmt"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/filters"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/planner"
	"github.com/spf13/cobra"
)

func (a *App) cmdUUID() *cobra.Command {
	var opts filters.Options
	var filename bool
	cmd := &cobra.Command{Use: "uuid", Short: "Print matching asset IDs, one per line", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, snap, err := a.loadSnapshot()
			if err != nil {
				return err
			}
			defer c.Close()
			res, err := filters.Apply(snap, opts)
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
	jsonRows := make([]any, 0, len(assets))
	var csvRows [][]string
	for _, asset := range assets {
		row := map[string]string{}
		for i, t := range ts {
			row[names[i]] = t.Text(asset)
		}
		if mode == "json" || mode == "jsonl" {
			jsonRows = append(jsonRows, row)
			continue
		}
		fields := make([]string, len(names))
		for i, key := range names {
			fields[i] = row[key]
		}
		csvRows = append(csvRows, fields)
	}
	if mode == "json" {
		return a.writeJSON(jsonRows)
	}
	if mode == "jsonl" {
		return a.writeJSONL(jsonRows)
	}
	return a.writeCSV(names, csvRows)
}

func optional(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
func coordinate(v *float64) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(*v)
}
