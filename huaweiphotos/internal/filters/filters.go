// Package filters implements the selection, de-duplication, ordering and limiting
// shared by query, template and export.
package filters

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/catalog"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/planner"
)

// Options are the shared selection flags. Repeated values of one option are ORed,
// different options are ANDed.
type Options struct {
	Center                                                 *[2]float64
	Radius                                                 float64
	Patterns, Extensions                                   []string
	MatchTemplate                                          string
	Inferred, LocalEdits                                   bool
	IDs, Albums, AlbumIDs, Names, SkipIDs                  []string
	RequireID, CaseSensitive, IgnoreCase, NotMissing       bool
	FromTime, ToTime                                       string
	InAlbum, NotInAlbum, NotEdited, NotLive, NotScreenshot bool
	NoKeyword, NoTitle, NoDescription                      bool
	Years                                                  []int
	From, FromDate, Before, ToDate                         string
	Types                                                  []string
	OnlyPhotos, OnlyMovies                                 bool
	Favorite, NotFavorite                                  bool
	Edited, Live, HasRaw, Screenshot                       bool
	Keywords, Persons, Places, Labels                      []string
	Titles, Descriptions                                   []string
	Location, NoLocation, NoPlace                          bool
	MinSize, MaxSize                                       string
	Duplicate, Missing                                     bool
	NewestFirst                                            bool
	Limit                                                  int
}

// Result is the ordered selection.
type Result struct {
	Assets []*model.Asset
	// DupGroup maps asset ID to its duplicate group key when Duplicate is set.
	DupGroup map[string]string
	// Notes are informational messages (unknown values, undetermined digests...).
	Notes []string
}

// ParseSize parses "123", "10KB", "5MB", "1.5GB" (decimal) or "2MiB" (binary).
func ParseSize(s string) (int64, error) {
	t := strings.ToUpper(strings.TrimSpace(s))
	mult := float64(1)
	for _, u := range []struct {
		suf string
		m   float64
	}{{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"TIB", 1 << 40},
		{"KB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"B", 1}} {
		if strings.HasSuffix(t, u.suf) {
			t, mult = strings.TrimSpace(strings.TrimSuffix(t, u.suf)), u.m
			break
		}
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil || f < 0 {
		return 0, apperr.Usagef("invalid size %q", s)
	}
	return int64(f * mult), nil
}

func validDate(flag, v string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return apperr.Usagef("--%s: invalid date %q (want YYYY-MM-DD)", flag, v)
	}
	return nil
}

func nextDay(d string) string {
	t, _ := time.Parse("2006-01-02", d)
	return t.AddDate(0, 0, 1).Format("2006-01-02")
}

type pred func(a *model.Asset) bool

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// Apply validates the options against the snapshot capabilities and selects assets.
func Apply(snap *catalog.Snapshot, o Options) (*Result, error) {
	caps := snap.Caps
	res := &Result{}
	var preds []pred
	need := func(ok bool, flag string) error {
		if !ok {
			return apperr.Usagef("--%s is not supported by this source (see info --capabilities)", flag)
		}
		return nil
	}
	unknown := map[string]int{}
	tri := func(flag string, get func(a *model.Asset) *bool, want bool) {
		preds = append(preds, func(a *model.Asset) bool {
			v := get(a)
			if v == nil {
				unknown[flag]++
				return false
			}
			return *v == want
		})
	}

	// identity
	fold := !o.CaseSensitive
	norm := func(s string) string {
		if fold {
			return strings.ToLower(s)
		}
		return s
	}
	if o.Center != nil {
		if err := need(caps.Location, "near"); err != nil {
			return nil, err
		}
		if !(o.Radius > 0 && o.Radius <= 20100) {
			return nil, apperr.Usagef("--radius-km must be positive and at most 20100")
		}
		x, y := o.Center[0], o.Center[1]
		preds = append(preds, func(a *model.Asset) bool {
			if a.Latitude == nil || a.Longitude == nil {
				return false
			}
			return gps2city.DistanceKM(x, y, *a.Latitude, *a.Longitude) <= o.Radius
		})
	}
	if o.LocalEdits {
		preds = append(preds, func(a *model.Asset) bool { _, ok := snap.Edits[a.ID]; return ok })
	}
	if o.Inferred {
		preds = append(preds, func(a *model.Asset) bool { return a.InferredGPS })
	}
	if len(o.Extensions) > 0 {
		exts := map[string]bool{}
		for _, ext := range o.Extensions {
			ext = strings.TrimPrefix(strings.TrimSpace(ext), ".")
			if ext == "" {
				return nil, apperr.Usagef("empty extension")
			}
			exts["."+norm(ext)] = true
		}
		preds = append(preds, func(a *model.Asset) bool { return exts[norm(path.Ext(a.Name))] })
	}
	if len(o.Patterns) > 0 {
		tmpl, err := planner.ParseText(o.MatchTemplate)
		if err != nil {
			return nil, err
		}
		var patterns []*regexp.Regexp
		for _, expr := range o.Patterns {
			if o.IgnoreCase {
				expr = "(?i)" + expr
			}
			rx, err := regexp.Compile(expr)
			if err != nil {
				return nil, apperr.Usagef("invalid --regex: %v", err)
			}
			patterns = append(patterns, rx)
		}
		preds = append(preds, func(a *model.Asset) bool {
			text := tmpl.Text(a)
			for _, rx := range patterns {
				if rx.MatchString(text) {
					return true
				}
			}
			return false
		})
	}
	if len(o.SkipIDs) > 0 {
		skip := map[string]bool{}
		for _, id := range o.SkipIDs {
			skip[id] = true
		}
		preds = append(preds, func(a *model.Asset) bool { return !skip[a.ID] })
	}
	if len(o.IDs) > 0 || o.RequireID {
		set := map[string]bool{}
		for _, id := range o.IDs {
			set[id] = true
		}
		preds = append(preds, func(a *model.Asset) bool { return set[a.ID] })
	}
	if len(o.Names) > 0 {
		preds = append(preds, func(a *model.Asset) bool {
			n := norm(a.Name)
			for _, s := range o.Names {
				if strings.Contains(n, norm(s)) {
					return true
				}
			}
			return false
		})
	}

	// albums
	if o.InAlbum || o.NotInAlbum {
		if err := need(caps.Albums, "in-album"); err != nil {
			return nil, err
		}
		preds = append(preds, func(a *model.Asset) bool { return (len(a.AlbumIDs) > 0) == o.InAlbum })
	}
	if len(o.Albums) > 0 || len(o.AlbumIDs) > 0 {
		if err := need(caps.Albums, "album"); err != nil {
			return nil, err
		}
		want := map[string]bool{}
		for _, id := range o.AlbumIDs {
			if snap.AlbumByID(id) == nil {
				return nil, apperr.Usagef("--album-id %q: no such album", id)
			}
			want[id] = true
		}
		for _, name := range o.Albums {
			var ids []string
			for _, al := range snap.Albums {
				if al.Name == name || (o.IgnoreCase && strings.EqualFold(al.Name, name)) {
					ids = append(ids, al.ID)
				}
			}
			switch len(ids) {
			case 0:
				return nil, apperr.Usagef("--album %q: no such album", name)
			case 1:
				want[ids[0]] = true
			default:
				return nil, apperr.Usagef("--album %q is ambiguous; use --album-id with one of: %s", name, strings.Join(ids, ", "))
			}
		}
		preds = append(preds, func(a *model.Asset) bool {
			for _, id := range a.AlbumIDs {
				if want[id] {
					return true
				}
			}
			return false
		})
	}

	// dates (local wall clock at capture place; undated assets never match)
	bounds, err := timeBounds(&o)
	if err != nil {
		return nil, err
	}
	preds = append(preds, bounds...)
	for _, d := range []struct{ f, v string }{{"from", o.From}, {"from-date", o.FromDate}, {"before", o.Before}, {"to-date", o.ToDate}} {
		if err := validDate(d.f, d.v); err != nil {
			return nil, err
		}
	}
	from := o.From
	if o.FromDate != "" {
		if from != "" && from != o.FromDate {
			return nil, apperr.Usagef("--from and --from-date disagree")
		}
		from = o.FromDate
	}
	if o.Before != "" && o.ToDate != "" {
		return nil, apperr.Usagef("--before and --to-date cannot be used together")
	}
	upper := o.Before // exclusive
	if o.ToDate != "" {
		upper = nextDay(o.ToDate)
	}
	if len(o.Years) > 0 || from != "" || upper != "" {
		years := map[int]bool{}
		for _, y := range o.Years {
			if y < 1800 || y > 9999 {
				return nil, apperr.Usagef("--year %d out of range", y)
			}
			years[y] = true
		}
		preds = append(preds, func(a *model.Asset) bool {
			d := a.Date()
			if d == "" {
				unknown["capture time"]++
				return false
			}
			if len(years) > 0 && !years[a.Year()] {
				return false
			}
			return (from == "" || d >= from) && (upper == "" || d < upper)
		})
	}

	// types
	types := map[string]bool{}
	for _, t := range o.Types {
		t = strings.ToLower(t)
		if t != model.TypePhoto && t != model.TypeVideo {
			return nil, apperr.Usagef("--type must be photo or video, got %q", t)
		}
		types[t] = true
	}
	if o.OnlyPhotos && o.OnlyMovies {
		return nil, apperr.Usagef("--only-photos and --only-movies are mutually exclusive")
	}
	if o.OnlyPhotos {
		types[model.TypePhoto] = true
	}
	if o.OnlyMovies {
		types[model.TypeVideo] = true
	}
	if len(types) > 0 {
		preds = append(preds, func(a *model.Asset) bool { return types[a.Type] })
	}

	// tri-state attributes
	if o.Favorite && o.NotFavorite {
		return nil, apperr.Usagef("--favorite and --not-favorite are mutually exclusive")
	}
	for _, f := range []struct {
		on   bool
		flag string
		ok   bool
		get  func(a *model.Asset) *bool
		want bool
	}{
		{o.Favorite, "favorite", caps.Favorite, func(a *model.Asset) *bool { return a.Favorite }, true},
		{o.NotFavorite, "not-favorite", caps.Favorite, func(a *model.Asset) *bool { return a.Favorite }, false},
		{o.NotEdited, "not-edited", caps.Edited, func(a *model.Asset) *bool { return a.Edited }, false},
		{o.NotLive, "not-live", caps.Live, func(a *model.Asset) *bool { return a.Live }, false},
		{o.NotScreenshot, "not-screenshot", caps.Screenshot, func(a *model.Asset) *bool { return a.Screenshot }, false},
		{o.Edited, "edited", caps.Edited, func(a *model.Asset) *bool { return a.Edited }, true},
		{o.Live, "live", caps.Live, func(a *model.Asset) *bool { return a.Live }, true},
		{o.HasRaw, "has-raw", caps.HasRaw, func(a *model.Asset) *bool { return a.HasRaw }, true},
		{o.Screenshot, "screenshot", caps.Screenshot, func(a *model.Asset) *bool { return a.Screenshot }, true},
	} {
		if !f.on {
			continue
		}
		if err := need(f.ok, f.flag); err != nil {
			return nil, err
		}
		tri(f.flag, f.get, f.want)
	}

	// location & place
	if o.Location && o.NoLocation {
		return nil, apperr.Usagef("--location and --no-location are mutually exclusive")
	}
	if o.Location || o.NoLocation {
		if err := need(caps.Location, "location"); err != nil {
			return nil, err
		}
		wantLoc := o.Location
		preds = append(preds, func(a *model.Asset) bool {
			if a.GPSPending {
				unknown["GPS"]++
				return false
			}
			has := a.Latitude != nil && a.Longitude != nil
			return has == wantLoc
		})
	}
	if o.NoPlace && len(o.Places) > 0 {
		return nil, apperr.Usagef("--place and --no-place are mutually exclusive")
	}
	if o.NoPlace {
		if err := need(caps.Places, "no-place"); err != nil {
			return nil, err
		}
		preds = append(preds, func(a *model.Asset) bool {
			if a.GPSPending {
				unknown["GPS"]++
				return false
			}
			return len(a.Places) == 0
		})
	}

	for _, f := range []struct {
		on, ok bool
		flag   string
		test   pred
	}{
		{o.NoKeyword, caps.Keywords, "no-keyword", func(a *model.Asset) bool { return len(a.Keywords) == 0 }},
		{o.NoTitle, caps.Title, "no-title", func(a *model.Asset) bool { return a.Title == nil || *a.Title == "" }},
		{o.NoDescription, caps.Description, "no-description", func(a *model.Asset) bool { return a.Description == nil || *a.Description == "" }},
	} {
		if f.on {
			if err := need(f.ok, f.flag); err != nil {
				return nil, err
			}
			preds = append(preds, f.test)
		}
	}
	// metadata lists
	for _, f := range []struct {
		vals      []string
		flag      string
		ok        bool
		substring bool
		get       func(a *model.Asset) []string
	}{
		{o.Keywords, "keyword", caps.Keywords, false, func(a *model.Asset) []string { return a.Keywords }},
		{o.Persons, "person", caps.Persons, false, func(a *model.Asset) []string { return a.Persons }},
		{o.Places, "place", caps.Places, true, func(a *model.Asset) []string { return a.Places }},
		{o.Labels, "label", caps.Labels, false, func(a *model.Asset) []string { return a.Labels }},
	} {
		if len(f.vals) == 0 {
			continue
		}
		if err := need(f.ok, f.flag); err != nil {
			return nil, err
		}
		f := f
		preds = append(preds, func(a *model.Asset) bool {
			l := f.get(a)
			if l == nil {
				unknown[f.flag]++
				return false
			}
			for _, v := range f.vals {
				if f.substring {
					lv := norm(v)
					for _, x := range l {
						if strings.Contains(norm(x), lv) {
							return true
						}
					}
				} else if (fold && containsFold(l, v)) || (!fold && slices.Contains(l, v)) {
					return true
				}
			}
			return false
		})
	}
	for _, f := range []struct {
		vals []string
		flag string
		ok   bool
		get  func(a *model.Asset) *string
	}{
		{o.Titles, "title", caps.Title, func(a *model.Asset) *string { return a.Title }},
		{o.Descriptions, "description", caps.Description, func(a *model.Asset) *string { return a.Description }},
	} {
		if len(f.vals) == 0 {
			continue
		}
		if err := need(f.ok, f.flag); err != nil {
			return nil, err
		}
		f := f
		preds = append(preds, func(a *model.Asset) bool {
			s := f.get(a)
			if s == nil {
				unknown[f.flag]++
				return false
			}
			for _, v := range f.vals {
				if strings.Contains(norm(*s), norm(v)) {
					return true
				}
			}
			return false
		})
	}

	// size
	if o.MinSize != "" || o.MaxSize != "" {
		var lo, hi int64 = -1, -1
		var err error
		if o.MinSize != "" {
			if lo, err = ParseSize(o.MinSize); err != nil {
				return nil, err
			}
		}
		if o.MaxSize != "" {
			if hi, err = ParseSize(o.MaxSize); err != nil {
				return nil, err
			}
		}
		preds = append(preds, func(a *model.Asset) bool {
			s := a.PrimarySize()
			if s < 0 {
				unknown["size"]++
				return false
			}
			return (lo < 0 || s >= lo) && (hi < 0 || s <= hi)
		})
	}
	if o.Limit < 0 {
		return nil, apperr.Usagef("--limit must be >= 0")
	}

	// selection
	for i := range snap.Assets {
		a := &snap.Assets[i]
		if a.Missing != o.Missing {
			continue
		}
		ok := true
		for _, p := range preds {
			if !p(a) {
				ok = false
				break
			}
		}
		if ok {
			res.Assets = append(res.Assets, a)
		}
	}

	if o.Duplicate {
		res.DupGroup = map[string]string{}
		groups := map[string][]*model.Asset{}
		undetermined := 0
		for _, a := range res.Assets {
			k, ok := contentKey(a)
			if !ok {
				undetermined++
				continue
			}
			groups[k] = append(groups[k], a)
		}
		kept := res.Assets[:0]
		for _, a := range res.Assets {
			k, ok := contentKey(a)
			if ok && len(groups[k]) > 1 {
				res.DupGroup[a.ID] = k[:16]
				kept = append(kept, a)
			}
		}
		res.Assets = kept
		if undetermined > 0 {
			res.Notes = append(res.Notes, fmt.Sprintf("%d item(s) have no content digest and were not checked for duplicates (run scan --digest)", undetermined))
		}
	}

	Sort(res.Assets, o.NewestFirst)
	if o.Limit > 0 && len(res.Assets) > o.Limit {
		res.Assets = res.Assets[:o.Limit]
	}
	keys := make([]string, 0, len(unknown))
	for k := range unknown {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		res.Notes = append(res.Notes, fmt.Sprintf("%d item(s) with unknown %s were not matched", unknown[k], k))
	}
	return res, nil
}

// contentKey builds the duplicate key from role:sha256 of every resource.
func contentKey(a *model.Asset) (string, bool) {
	if len(a.Resources) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(a.Resources))
	for _, r := range a.Resources {
		if r.SHA256 == "" {
			return "", false
		}
		parts = append(parts, r.Role+":"+r.SHA256)
	}
	sort.Strings(parts)
	// group key starts with the primary digest for readability
	return a.Primary().SHA256 + "|" + strings.Join(parts, ","), true
}

// Sort orders by capture time (undated last) then ID.
func Sort(as []*model.Asset, newestFirst bool) {
	sort.SliceStable(as, func(i, j int) bool {
		a, b := as[i], as[j]
		if (a.TakenLocal == "") != (b.TakenLocal == "") {
			return a.TakenLocal != ""
		}
		if a.TakenLocal != b.TakenLocal {
			if newestFirst {
				return a.TakenLocal > b.TakenLocal
			}
			return a.TakenLocal < b.TakenLocal
		}
		return a.ID < b.ID
	})
}
