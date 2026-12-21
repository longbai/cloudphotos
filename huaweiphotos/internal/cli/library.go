package cli

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/catalog"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/manifest"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/spf13/cobra"
)

func (a *App) otherSnapshot(profile string) (*catalog.Snapshot, error) {
	app := *a
	app.Profile = profile
	c, _, s, err := app.loadSnapshot()
	if err != nil {
		return nil, err
	}
	c.Close()
	return s, nil
}
func byDigest(s *catalog.Snapshot) map[string][]*model.Asset {
	m := map[string][]*model.Asset{}
	for i := range s.Assets {
		a := &s.Assets[i]
		if r := a.Primary(); !a.Missing && r != nil && r.SHA256 != "" {
			m[r.SHA256] = append(m[r.SHA256], a)
		}
	}
	return m
}
func mergeMetadata(e *catalog.Edit, a, b *model.Asset) {
	if b.TakenLocal != "" && (b.TakenLocal != a.TakenLocal || b.TakenOffset != a.TakenOffset) {
		e.Taken = &b.TakenLocal
		e.Offset = &b.TakenOffset
	}
	if b.Title != nil {
		e.Title = b.Title
	}
	if b.Description != nil {
		e.Description = b.Description
	}
	if b.Favorite != nil {
		e.Favorite = b.Favorite
	}
	if len(b.Keywords) > 0 {
		e.Keywords = combine(a.Keywords, b.Keywords)
	}
	if len(b.Persons) > 0 {
		e.Persons = combine(a.Persons, b.Persons)
	}
	if len(b.Labels) > 0 {
		e.Labels = combine(a.Labels, b.Labels)
	}
	for _, v := range b.AlbumNames {
		if !slices.Contains(a.AlbumNames, v) {
			e.Albums = combine(e.Albums, []string{v})
		}
	}
	if b.Latitude != nil && b.Longitude != nil && !(b.InferredGPS && a.Latitude != nil && !a.InferredGPS) {
		setPosition(e, *b.Latitude, *b.Longitude, b.InferredGPS)
		if len(b.Places) > 0 {
			e.Places = b.Places
		}
	}
}

func (a *App) cmdCompare() *cobra.Command {
	var details bool
	cmd := &cobra.Command{Use: "compare [LEFT_PROFILE] RIGHT_PROFILE", Short: "Compare indexed originals by SHA-256, counting copies", Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode, err := a.format(false)
			if err != nil {
				return err
			}
			left, right := a.Profile, args[len(args)-1]
			if len(args) == 2 {
				left = args[0]
			}
			x, err := a.otherSnapshot(left)
			if err != nil {
				return err
			}
			y, err := a.otherSnapshot(right)
			if err != nil {
				return err
			}
			mx, my := byDigest(x), byDigest(y)
			var common int
			for k, g := range mx {
				common += min(len(g), len(my[k]))
			}
			type diff struct {
				Profile   string   `json:"profile"`
				Only      int      `json:"only"`
				Unknown   int      `json:"unknown_digest"`
				IDs       []string `json:"only_ids,omitempty"`
				Unchecked []string `json:"unchecked_ids,omitempty"`
			}
			side := func(name string, s *catalog.Snapshot, m, n map[string][]*model.Asset) diff {
				d := diff{Profile: name}
				for k, g := range m {
					for _, v := range g[min(len(g), len(n[k])):] {
						d.Only++
						if details {
							d.IDs = append(d.IDs, v.ID)
						}
					}
				}
				for i := range s.Assets {
					v := &s.Assets[i]
					if !v.Missing && (v.Primary() == nil || v.Primary().SHA256 == "") {
						d.Unknown++
						if details {
							d.Unchecked = append(d.Unchecked, v.ID)
						}
					}
				}
				sort.Strings(d.IDs)
				return d
			}
			l, r := side(left, x, mx, my), side(right, y, my, mx)
			if mode == "json" {
				return a.writeJSON(map[string]any{"matched": common, "left": l, "right": r})
			}
			fmt.Fprintf(a.Out, "Matched originals: %d\n", common)
			for _, d := range []diff{l, r} {
				fmt.Fprintf(a.Out, "%s: %d unmatched copies, %d without digest\n", d.Profile, d.Only, d.Unknown)
				for _, id := range d.IDs {
					fmt.Fprintln(a.Out, "  only", id)
				}
				for _, id := range d.Unchecked {
					fmt.Fprintln(a.Out, "  unchecked", id)
				}
			}
			if l.Unknown+r.Unknown > 0 {
				fmt.Fprintln(a.Err, "Run scan --digest for the profiles without hashes.")
			}
			return nil
		}}
	cmd.Flags().BoolVar(&details, "details", false, "Include unmatched and unchecked asset IDs")
	return cmd
}

func (a *App) cmdBackup(name string) *cobra.Command {
	var details bool
	short := "Inspect tracked files in an export destination"
	if name == "orphans" {
		short = "List files outside the export manifest, without deleting anything"
	}
	cmd := &cobra.Command{Use: name + " DEST", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode, err := a.format(false)
			if err != nil {
				return err
			}
			dest, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			m, err := manifest.Open(dest, false, true)
			if err != nil {
				return err
			}
			defer m.Close()
			outs, err := m.Outputs()
			if err != nil {
				return err
			}
			if name == "orphans" {
				known := map[string]bool{}
				for _, o := range outs {
					known[o.RelPath] = true
				}
				paths := []string{}
				err = filepath.WalkDir(dest, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if cmd.Context().Err() != nil {
						return cmd.Context().Err()
					}
					if p == filepath.Join(dest, manifest.Dir) {
						return fs.SkipDir
					}
					if d.IsDir() || !d.Type().IsRegular() {
						return nil
					}
					rel, err := filepath.Rel(dest, p)
					if err != nil {
						return err
					}
					rel = filepath.ToSlash(rel)
					if !known[rel] {
						paths = append(paths, rel)
					}
					return nil
				})
				if err != nil {
					return err
				}
				if mode == "json" {
					return a.writeJSON(map[string]any{"count": len(paths), "paths": paths})
				}
				for _, p := range paths {
					fmt.Fprintln(a.Out, p)
				}
				return nil
			}
			counts := map[string]int{}
			var items []map[string]any
			for _, o := range outs {
				counts[o.Status]++
				if details {
					items = append(items, map[string]any{"id": o.AssetID, "path": o.RelPath, "role": o.Role, "status": o.Status, "sha256": o.SHA256, "size": o.Size})
				}
			}
			var failures, runs int
			if err := m.DB.QueryRow("SELECT COUNT(*) FROM failures WHERE resolved=0").Scan(&failures); err != nil {
				return err
			}
			if err := m.DB.QueryRow("SELECT COUNT(*) FROM runs").Scan(&runs); err != nil {
				return err
			}
			if mode == "json" {
				return a.writeJSON(map[string]any{"runs": runs, "outputs": len(outs), "status": counts, "unresolved": failures, "items": items})
			}
			fmt.Fprintf(a.Out, "Runs: %d, tracked files: %d, committed: %d, unresolved failures: %d\n", runs, len(outs), counts[manifest.StatusCommitted], failures)
			for _, o := range items {
				fmt.Fprintf(a.Out, "%s\t%s\t%s\n", o["status"], o["id"], o["path"])
			}
			return nil
		}}
	if name == "exportdb" {
		cmd.Flags().BoolVar(&details, "details", false, "Include tracked paths and IDs")
	}
	return cmd
}
