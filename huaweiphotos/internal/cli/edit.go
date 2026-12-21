package cli

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/catalog"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/filters"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
	"github.com/spf13/cobra"
)

func combine(base, more []string) []string {
	out := slices.Clone(base)
	for _, v := range more {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func setPosition(e *catalog.Edit, lat, lon float64, inferred bool) {
	e.Latitude, e.Longitude, e.Inferred = &lat, &lon, inferred
	e.Places = []string{}
	if address := gps2city.Address(lat, lon); address != "" {
		e.Places = []string{address}
	}
}

func parsePosition(v string) (float64, float64, error) {
	x, y, _ := strings.Cut(v, ",")
	lat, e1 := strconv.ParseFloat(strings.TrimSpace(x), 64)
	lon, e2 := strconv.ParseFloat(strings.TrimSpace(y), 64)
	if e1 != nil || e2 != nil || !source.ValidGPS(&lat, &lon) {
		return 0, 0, apperr.Usagef("expected valid latitude,longitude")
	}
	return lat, lon, nil
}

const wallTime = "2006-01-02T15:04:05"

type timedAsset struct {
	when  time.Time
	asset *model.Asset
}

func capture(a *model.Asset) (time.Time, error) {
	if a.TakenOffset == "" {
		return time.Parse(wallTime, a.TakenLocal)
	}
	return time.Parse(time.RFC3339, a.TakenLocal+a.TakenOffset)
}

// Keep floating wall times separate from known instants. Never propagate an
// inferred coordinate to more files, including on later runs.
func neighbors(s *catalog.Snapshot) func(*model.Asset, time.Duration) *model.Asset {
	groups := map[bool][]timedAsset{}
	for i := range s.Assets {
		a := &s.Assets[i]
		if a.Missing || a.InferredGPS || !source.ValidGPS(a.Latitude, a.Longitude) {
			continue
		}
		if t, err := capture(a); err == nil {
			z := a.TakenOffset != ""
			groups[z] = append(groups[z], timedAsset{t, a})
		}
	}
	for _, g := range groups {
		sort.SliceStable(g, func(i, j int) bool { return g[i].when.Before(g[j].when) })
	}
	return func(a *model.Asset, window time.Duration) *model.Asset {
		if a.Latitude != nil || a.Longitude != nil || a.GPSPending {
			return nil
		}
		t, err := capture(a)
		if err != nil {
			return nil
		}
		g := groups[a.TakenOffset != ""]
		i := sort.Search(len(g), func(i int) bool { return !g[i].when.Before(t) })
		var best *model.Asset
		for _, j := range []int{i - 1, i} {
			if j < 0 || j >= len(g) {
				continue
			}
			d := g[j].when.Sub(t).Abs()
			if d <= window {
				window = d
				best = g[j].asset
			}
		}
		return best
	}
}

func (a *App) cmdEdit(name, short string) *cobra.Command {
	var o filters.Options
	var apply, reset, resetPosition, favorite, details bool
	var title, description, coords, place, offset, taken string
	var keywords, persons, labels, albums []string
	var shift, window time.Duration
	cmd := &cobra.Command{Use: name, Short: short + " (preview unless --apply)", Args: cobra.NoArgs}
	a.addFilterFlags(cmd, &o)
	f := cmd.Flags()
	f.BoolVar(&details, "details", false, "Show proposed local metadata per asset")
	f.BoolVar(&apply, "apply", false, "Commit changes to this local profile only")
	switch name {
	case "edit":
		cmd.Aliases = []string{"batch-edit"}
		f.StringVar(&title, "set-title", "", "Replace the title")
		f.StringVar(&description, "set-description", "", "Replace the description")
		f.BoolVar(&favorite, "set-favorite", false, "Set favorite status, use =false to clear")
		f.StringArrayVar(&keywords, "add-keyword", nil, "Add keyword")
		f.StringArrayVar(&persons, "add-person", nil, "Add a person name")
		f.StringArrayVar(&labels, "add-label", nil, "Add a label")
		f.StringArrayVar(&albums, "add-album", nil, "Add to a local album")
		f.StringVar(&coords, "set-gps", "", "Set latitude,longitude")
		f.StringVar(&place, "set-place", "", "Set a place name")
		f.BoolVar(&resetPosition, "reset-gps", false, "Remove only local coordinates and place overrides")
		f.BoolVar(&reset, "reset", false, "Remove all local overrides on selected assets")
	case "timewarp":
		f.DurationVar(&shift, "shift", 0, "Adjust local capture time, e.g. -1h30m")
		f.StringVar(&offset, "offset", "", "Set UTC offset without changing clock time (+08:00 or Z)")
		f.StringVar(&taken, "set-time", "", "Set local capture time (YYYY-MM-DDTHH:MM:SS)")
		cmd.MarkFlagsMutuallyExclusive("shift", "set-time")
	case "add-locations":
		f.DurationVar(&window, "window", 5*time.Minute, "Maximum distance in time from a located item")
	case "sync":
		cmd.Use = "sync SOURCE_PROFILE"
		cmd.Args = cobra.ExactArgs(1)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		mode, err := a.format(false)
		if err != nil {
			return err
		}
		if o.Missing {
			return apperr.Usagef("cannot edit missing assets")
		}
		if name == "edit" {
			changes := 0
			for _, k := range []string{"set-title", "set-description", "set-favorite", "add-keyword", "add-person", "add-label", "add-album", "set-gps", "set-place"} {
				if f.Changed(k) {
					changes++
				}
			}
			if reset && resetPosition || (reset || resetPosition) && changes > 0 || !reset && !resetPosition && changes == 0 {
				return apperr.Usagef("provide changes or one reset option alone")
			}
			for _, vs := range [][]string{keywords, persons, labels, albums} {
				for _, v := range vs {
					if strings.TrimSpace(v) == "" {
						return apperr.Usagef("empty metadata name")
					}
				}
			}
		}
		var lat, lon float64
		if f.Changed("set-gps") {
			lat, lon, err = parsePosition(coords)
			if err != nil {
				return err
			}
		}
		if name == "timewarp" {
			if shift == 0 && offset == "" && taken == "" {
				return apperr.Usagef("specify --shift, --set-time or --offset")
			}
			if shift%time.Second != 0 {
				return apperr.Usagef("--shift must use whole seconds")
			}
			if offset != "" {
				if z, parseErr := time.Parse("Z07:00", offset); parseErr != nil || offset != "Z" && (z.Format("-07:00") != offset || offset[1:3] > "23") {
					return apperr.Usagef("invalid offset")
				}
			}
			if taken != "" {
				if _, err = time.Parse(wallTime, taken); err != nil {
					return apperr.Usagef("invalid capture time")
				}
			}
		}
		c, _, snap, err := a.loadSnapshot()
		if err != nil {
			return err
		}
		defer c.Close()
		res, err := filters.Apply(snap, o)
		if err != nil {
			return err
		}
		var nearest func(*model.Asset, time.Duration) *model.Asset
		var matching map[string][]*model.Asset
		if name == "add-locations" {
			if window <= 0 {
				return apperr.Usagef("--window must be positive")
			}
			nearest = neighbors(snap)
		}
		if name == "sync" {
			if args[0] == a.Profile {
				return apperr.Usagef("specify a different source profile")
			}
			other, err := a.otherSnapshot(args[0])
			if err != nil {
				return err
			}
			matching = byDigest(other)
		}
		updates := map[*model.Asset]*catalog.Edit{}
		var examples []string
		type proposal struct {
			ID   string        `json:"id"`
			Edit *catalog.Edit `json:"overrides"`
		}
		var proposals []proposal
		for _, as := range res.Assets {
			e, exists := snap.Edits[as.ID]
			if reset {
				if !exists {
					continue
				}
				updates[as] = nil
			} else if resetPosition {
				if e.Latitude == nil && e.Places == nil {
					continue
				}
				e.Latitude, e.Longitude, e.Places, e.Inferred = nil, nil, nil, false
				if reflect.DeepEqual(e, catalog.Edit{}) {
					updates[as] = nil
				} else {
					updates[as] = &e
				}
			} else {
				switch name {
				case "edit":
					if f.Changed("set-title") {
						e.Title = &title
					}
					if f.Changed("set-description") {
						e.Description = &description
					}
					if f.Changed("set-favorite") {
						e.Favorite = &favorite
					}
					if f.Changed("set-gps") {
						setPosition(&e, lat, lon, false)
					}
					if f.Changed("set-place") {
						e.Places = combine([]string{}, []string{place})
					}
					if len(keywords) > 0 {
						e.Keywords = combine(as.Keywords, keywords)
					}
					if len(persons) > 0 {
						e.Persons = combine(as.Persons, persons)
					}
					if len(labels) > 0 {
						e.Labels = combine(as.Labels, labels)
					}
					for _, v := range albums {
						if !slices.Contains(as.AlbumNames, v) {
							e.Albums = combine(e.Albums, []string{v})
						}
					}
				case "timewarp":
					if taken != "" {
						e.Taken = &taken
					} else {
						t, err := time.Parse(wallTime, as.TakenLocal)
						if err != nil {
							continue
						}
						if shift != 0 {
							v := t.Add(shift).Format(wallTime)
							e.Taken = &v
						}
					}
					if offset != "" {
						e.Offset = &offset
					}
				case "add-locations":
					near := nearest(as, window)
					if near == nil {
						continue
					}
					setPosition(&e, *near.Latitude, *near.Longitude, true)
				case "sync":
					if as.Primary() == nil {
						continue
					}
					candidates := matching[as.Primary().SHA256]
					if len(candidates) != 1 {
						continue
					}
					mergeMetadata(&e, as, candidates[0])
				}
				if reflect.DeepEqual(e, snap.Edits[as.ID]) {
					continue
				}
				updates[as] = &e
			}
			if details {
				proposals = append(proposals, proposal{as.ID, updates[as]})
			}
			if len(examples) < 5 {
				examples = append(examples, as.ID)
			}
		}
		if apply && len(updates) > 0 {
			if err := c.ApplyEdits(cmd.Context(), snap, updates); err != nil {
				return err
			}
		}
		if mode == "json" || details {
			return a.writeJSON(map[string]any{"applied": apply, "selected": len(res.Assets), "changes": len(updates), "sample_ids": examples, "items": proposals})
		}
		action := "Preview"
		if apply {
			action = "Applied"
		}
		fmt.Fprintf(a.Out, "%s: %d of %d items in local profile %s\n", action, len(updates), len(res.Assets), a.Profile)
		if !apply && len(updates) > 0 {
			fmt.Fprintln(a.Out, "Add --apply to save local changes.")
		}
		return nil
	}
	return cmd
}
