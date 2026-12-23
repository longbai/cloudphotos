package planner

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/internal/gallery/manifest"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// Export modes.
const (
	ModeFirst        = "first"
	ModeUpdate       = "update"
	ModeOnlyNew      = "only-new"
	ModeUpdateErrors = "update-errors"
)

// Plan actions.
const (
	ActWrite   = "write"   // new file at a newly allocated path
	ActRewrite = "rewrite" // managed file missing on disk: write again at the same path
	ActCheck   = "check"   // compare content before deciding
	ActSkip    = "skip"
	ActFail    = "fail"
	ActSidecar = "sidecar" // sidecar evaluated at execution time
)

// SidecarRole is the role name used for JSON sidecar rows in the manifest.
const (
	SidecarRole    = "sidecar"
	SidecarXMPRole = "sidecar_xmp"
)

// Options control planning.
type Options struct {
	Renderer        *Renderer
	Mode            string
	Sidecar         bool
	SidecarXMP      bool
	RequireOriginal bool
	SkipRoles       map[string]bool
	Dest            string // destination root used to detect unmanaged files; may not exist yet
}

// Item is one planned output.
type Item struct {
	Asset     *model.Asset
	Res       *model.Resource // nil for sidecars
	Kind      string
	RelPath   string
	Action    string
	Reason    string
	Existing  *manifest.Output // managed row reused, rewritten or checked
	Supersede *manifest.Output // managed row retired when this item is written to a new path
	Renamed   bool
	Missing   []string
}

// AssetPlan groups the items of one asset.
type AssetPlan struct {
	Asset    *model.Asset
	Media    []*Item
	Sidecars []*Sidecar
}

// Stats summarizes a plan.
type Stats struct {
	Assets         int   `json:"assets"`
	Files          int   `json:"files"`
	ToWrite        int   `json:"to_write"`
	BytesToWrite   int64 `json:"bytes_to_write"`
	UnknownSize    int   `json:"unknown_size"`
	ToCheck        int   `json:"to_check"`
	Skipped        int   `json:"skipped"`
	Renamed        int   `json:"renamed"`
	UnknownQuality int   `json:"unknown_quality"`
	Failed         int   `json:"failed"`
	Sidecars       int   `json:"sidecars"`
}

// Plan is the full export plan.
type Plan struct {
	Assets  []*AssetPlan
	Stats   Stats
	Alloc   *Allocator
	Current map[string]*manifest.Output // current managed row per (asset, role, kind)
}

// Allocator hands out non-conflicting relative paths.
type Allocator struct {
	used map[string]bool
	dest string
}

// NewAllocator reserves every managed path (any state) of the manifest.
func NewAllocator(dest string, outputs []manifest.Output) *Allocator {
	a := &Allocator{used: map[string]bool{}, dest: dest}
	for _, o := range outputs {
		a.used[o.PathKey] = true
	}
	return a
}

func (a *Allocator) free(rel string) bool {
	if a.used[PathKey(rel)] {
		return false
	}
	if a.dest != "" {
		if _, err := os.Lstat(filepath.Join(a.dest, filepath.FromSlash(rel))); err == nil || !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// Take returns desired if free, otherwise desired with a stable ID digest suffix,
// lengthened until free. also returns companion paths (e.g. the sidecar) that must be free too.
func (a *Allocator) Take(desired, assetID string, also func(string) []string) (string, bool) {
	try := func(p string) bool {
		if !a.free(p) {
			return false
		}
		if also != nil {
			for _, x := range also(p) {
				if !a.free(x) {
					return false
				}
			}
		}
		return true
	}
	cand := desired
	renamed := false
	if !try(cand) {
		renamed = true
		found := false
		for n := 8; n <= 64; n += 4 {
			cand = InsertSuffix(desired, "__"+IDDigest(assetID, "", n))
			if try(cand) {
				found = true
				break
			}
		}
		for k := 2; !found; k++ {
			cand = InsertSuffix(desired, "__"+IDDigest(assetID, "", 64)+"_"+strconv.Itoa(k))
			found = try(cand)
		}
	}
	a.used[PathKey(cand)] = true
	if also != nil {
		for _, x := range also(cand) {
			a.used[PathKey(x)] = true
		}
	}
	return cand, renamed
}

// Sidecar ties an output to its format throughout allocation, preview and export.
type Sidecar struct {
	Item
	Role, Extension string
}

// acceptableQuality applies the original-quality policy.
func acceptableQuality(r *model.Resource, strict bool) (bool, string) {
	switch r.Quality {
	case model.QualityPreview:
		return false, "preview_not_original"
	case model.QualityOriginal:
		return true, ""
	case model.QualityEdited:
		if r.Role == model.RoleEdited || !strict {
			return true, ""
		}
		return false, "not_original"
	}
	if strict {
		return false, "quality_unknown"
	}
	return true, ""
}

// Build computes the export plan for the selected assets (already ordered).
func Build(assets []*model.Asset, outputs []manifest.Output, failures map[string]bool, o Options) *Plan {
	p := &Plan{Alloc: NewAllocator(o.Dest, outputs), Current: map[string]*manifest.Output{}}
	ever := map[string]bool{}
	for i := range outputs {
		out := &outputs[i]
		k := manifest.OutputKey(out.AssetID, out.Role, out.Kind)
		if out.Status == manifest.StatusCommitted || out.Status == manifest.StatusSuperseded {
			ever[k] = true
		}
		if out.Status != manifest.StatusSuperseded {
			p.Current[k] = out // later rows win
		}
	}
	rkey := o.Renderer.Key()

	type pending struct {
		item    *Item
		desired string
		primary bool
	}
	var toAlloc []pending
	type format struct{ role, ext string }
	var formats []format
	if o.Sidecar {
		formats = append(formats, format{SidecarRole, ".json"})
	}
	if o.SidecarXMP {
		formats = append(formats, format{SidecarXMPRole, ".xmp"})
	}

	for _, a := range assets {
		ap := &AssetPlan{Asset: a}
		var res []*model.Resource
		for i := range a.Resources {
			if !o.SkipRoles[a.Resources[i].Role] {
				res = append(res, &a.Resources[i])
			}
		}
		paths, missing := o.Renderer.RenderAsset(a, res)
		for i, r := range res {
			it := &Item{Asset: a, Res: r, Kind: manifest.KindMedia, RelPath: paths[i], Missing: missing}
			ap.Media = append(ap.Media, it)
			k := manifest.OutputKey(a.ID, r.Role, manifest.KindMedia)
			cur := p.Current[k]
			if ok, why := acceptableQuality(r, o.RequireOriginal); !ok {
				it.Action, it.Reason = ActFail, why
				continue
			}
			switch {
			case o.Mode == ModeOnlyNew && ever[k]:
				it.Action, it.Reason = ActSkip, "already_exported"
			case o.Mode == ModeUpdateErrors && !failures[k]:
				it.Action, it.Reason = ActSkip, "no_error"
			}
			if it.Action == ActSkip {
				if cur != nil {
					it.RelPath, it.Existing = cur.RelPath, cur
				}
				continue
			}
			decide(it, cur, rkey, o.Dest)
			if it.Action == ActWrite {
				toAlloc = append(toAlloc, pending{it, paths[i], r == a.Primary()})
			}
		}
		for _, format := range formats {
			ap.Sidecars = append(ap.Sidecars, &Sidecar{Item: Item{Asset: a, Kind: manifest.KindSidecar, Action: ActSidecar}, Role: format.role, Extension: format.ext})
		}
		p.Assets = append(p.Assets, ap)
	}

	// Allocate new paths in stable ID order so the first of a set of same-named items keeps the plain name.
	sort.SliceStable(toAlloc, func(i, j int) bool {
		a, b := toAlloc[i].item, toAlloc[j].item
		if a.Asset.ID != b.Asset.ID {
			return a.Asset.ID < b.Asset.ID
		}
		return model.RoleOrder(a.Res.Role) < model.RoleOrder(b.Res.Role)
	})
	for _, pd := range toAlloc {
		var also func(string) []string
		if pd.primary && len(formats) > 0 {
			also = func(s string) []string {
				var paths []string
				for _, f := range formats {
					if p.Current[manifest.OutputKey(pd.item.Asset.ID, f.role, manifest.KindSidecar)] == nil {
						paths = append(paths, s+f.ext)
					}
				}
				return paths
			}
		}
		pd.item.RelPath, pd.item.Renamed = p.Alloc.Take(pd.desired, pd.item.Asset.ID, also)
	}

	// Sidecar paths and tentative actions.
	planSidecar := func(ap *AssetPlan, sc *Sidecar) {
		key := manifest.OutputKey(ap.Asset.ID, sc.Role, manifest.KindSidecar)
		cur := p.Current[key]
		active := false
		for _, it := range ap.Media {
			if it.Action == ActWrite || it.Action == ActRewrite || it.Action == ActCheck {
				active = true
			}
		}
		switch o.Mode {
		case ModeOnlyNew:
			if !active {
				sc.Action, sc.Reason = ActSkip, "already_exported"
			}
		case ModeUpdateErrors:
			if !active && !failures[key] {
				sc.Action, sc.Reason = ActSkip, "no_error"
			}
		}
		var primary *Item
		for _, it := range ap.Media {
			if it.Res == ap.Asset.Primary() {
				primary = it
			}
		}
		if primary == nil && len(ap.Media) > 0 {
			primary = ap.Media[0]
		}
		if primary == nil {
			sc.Action, sc.Reason = ActSkip, "no_media"
			return
		}
		primaryMoved := primary.Existing != nil && primary.RelPath != primary.Existing.RelPath
		if cur != nil && cur.TemplateKey == rkey && !primaryMoved {
			sc.RelPath, sc.Existing = cur.RelPath, cur
			return
		}
		if cur != nil {
			sc.Supersede = cur
		}
		if sc.Action == ActSkip {
			return
		}
		want := primary.RelPath + sc.Extension
		if p.Alloc.used[PathKey(want)] && primary.Action == ActWrite {
			sc.RelPath = want // reserved together with the media path
		} else {
			sc.RelPath, sc.Renamed = p.Alloc.Take(want, ap.Asset.ID, nil)
		}
	}
	// Stats
	for _, ap := range p.Assets {
		p.Stats.Assets++
		for _, it := range ap.Media {
			p.Stats.Files++
			if it.Res.Quality == model.QualityUnknown {
				p.Stats.UnknownQuality++
			}
			if it.Renamed {
				p.Stats.Renamed++
			}
			switch it.Action {
			case ActWrite, ActRewrite:
				p.Stats.ToWrite++
				if it.Res.Size >= 0 {
					p.Stats.BytesToWrite += it.Res.Size
				} else {
					p.Stats.UnknownSize++
				}
			case ActCheck:
				p.Stats.ToCheck++
			case ActSkip:
				p.Stats.Skipped++
			case ActFail:
				p.Stats.Failed++
			}
		}
		for _, sc := range ap.Sidecars {
			planSidecar(ap, sc)
			if sc.Action != ActSkip {
				p.Stats.Sidecars++
			}
		}
	}
	return p
}

// decide applies the incremental rules to one media item with a managed row cur.
func decide(it *Item, cur *manifest.Output, rkey, dest string) {
	r := it.Res
	if cur == nil {
		it.Action, it.Reason = ActWrite, "new"
		return
	}
	if cur.TemplateKey != rkey {
		it.Action, it.Reason, it.Supersede = ActWrite, "template_changed", cur
		return
	}
	it.Existing = cur
	it.RelPath = cur.RelPath
	fi, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(cur.RelPath)))
	if err != nil && os.IsNotExist(err) {
		it.Action, it.Reason = ActRewrite, "missing_on_disk"
		if cur.Status == manifest.StatusPending {
			it.Reason = "interrupted"
		}
		return
	}
	if r.Version != "" && cur.Version != "" && r.Version != cur.Version {
		it.Action, it.Reason, it.Supersede, it.Existing = ActWrite, "source_changed", cur, nil
		return
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != cur.Size {
		it.Action, it.Reason, it.Supersede, it.Existing = ActWrite, "target_modified", cur, nil
		return
	}
	switch {
	case cur.Status == manifest.StatusPending:
		it.Action, it.Reason = ActCheck, "interrupted"
	case cur.NeedsRecheck:
		it.Action, it.Reason = ActCheck, "verify_flagged"
	case fi.ModTime().UnixNano() != cur.MtimeNs:
		it.Action, it.Reason = ActCheck, "mtime_changed"
	case r.Version == "" || cur.Version == "":
		it.Action, it.Reason = ActCheck, "no_reliable_version"
	default:
		it.Action, it.Reason = ActSkip, "up_to_date"
	}
}

// IsUnderOrEqual reports whether p equals base or lies inside it (both cleaned absolute paths).
func IsUnderOrEqual(p, base string) bool {
	if p == base {
		return true
	}
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
