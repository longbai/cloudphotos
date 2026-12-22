package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

const pageSize = 500

// entry is one regular file found inside an offline source.
type entry struct {
	rel     string // slash-separated path relative to the root
	ord     int    // occurrence number for duplicate names inside one ZIP (0 = first)
	size    int64
	version string
	locator string
}

func (e entry) idKey() string {
	if e.ord == 0 {
		return e.rel
	}
	return e.rel + "#" + strconv.Itoa(e.ord)
}

// backend is what directory and ZIP sources provide to the shared offline logic.
type backend interface {
	entries(ctx context.Context) ([]entry, []string, error)
	open(ctx context.Context, locator string, offset int64) (io.ReadCloser, error)
	readIndex() ([]byte, error) // nil, nil when absent
}

// offline implements Source for local directories and ZIP archives.
type offline struct {
	key      string
	be       backend
	rangeOK  bool
	mu       sync.Mutex
	ready    bool
	err      error
	caps     model.Capabilities
	albums   []model.Album
	assets   []model.Asset
	byID     map[string]int
	warnings []string
}

func (o *offline) Key() string { return o.key }

func (o *offline) prepare(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ready {
		return o.err
	}
	err := o.build(ctx)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	o.err = err
	o.ready = true
	return o.err
}

func (o *offline) Capabilities(ctx context.Context) (model.Capabilities, error) {
	if err := o.prepare(ctx); err != nil {
		return model.Capabilities{}, err
	}
	return o.caps, nil
}

func (o *offline) ListAlbums(ctx context.Context) ([]model.Album, error) {
	if err := o.prepare(ctx); err != nil {
		return nil, err
	}
	return o.albums, nil
}

func (o *offline) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	if err := o.prepare(ctx); err != nil {
		return nil, "", err
	}
	start := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 || n > len(o.assets) {
			return nil, "", fmt.Errorf("invalid cursor %q", cursor)
		}
		start = n
	}
	end := start + pageSize
	if end >= len(o.assets) {
		return append([]model.Asset(nil), o.assets[start:]...), "", nil
	}
	return append([]model.Asset(nil), o.assets[start:end]...), strconv.Itoa(end), nil
}

func (o *offline) ListResources(ctx context.Context, assetID string) ([]model.Resource, error) {
	if err := o.prepare(ctx); err != nil {
		return nil, err
	}
	i, ok := o.byID[assetID]
	if !ok {
		return nil, ErrNotFound
	}
	return o.assets[i].Resources, nil
}

func (o *offline) OpenStream(ctx context.Context, res model.Resource, offset int64) (io.ReadCloser, error) {
	if res.SourceKey != o.key {
		return nil, fmt.Errorf("resource %s belongs to another source: %w", res.Name, ErrNotFound)
	}
	return o.be.open(ctx, res.Locator, offset)
}

func (o *offline) Warnings() []string { return o.warnings }

// ---- index file ----

type indexFile struct {
	Albums []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"albums"`
	Assets []indexAsset `json:"assets"`
}

type indexAsset struct {
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Type        string   `json:"type"`
	Taken       string   `json:"taken"`
	Latitude    *float64 `json:"latitude"`
	Longitude   *float64 `json:"longitude"`
	Favorite    *bool    `json:"favorite"`
	Edited      *bool    `json:"edited"`
	Live        *bool    `json:"live"`
	Screenshot  *bool    `json:"screenshot"`
	HasRaw      *bool    `json:"has_raw"`
	Title       *string  `json:"title"`
	Description *string  `json:"description"`
	Keywords    []string `json:"keywords"`
	Persons     []string `json:"persons"`
	Places      []string `json:"places"`
	Labels      []string `json:"labels"`
	Albums      []string `json:"albums"`
	Resources   []struct {
		Role    string `json:"role"`
		Path    string `json:"path"`
		Quality string `json:"quality"`
		SHA256  string `json:"sha256"`
	} `json:"resources"`
}

// ParseTaken splits "2025-03-01T10:00:00+08:00" into local time and offset.
// A date-only value is accepted as midnight local time.
func ParseTaken(s string) (local, offset string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) == 10 {
		s += "T00:00:00"
	}
	if len(s) < 19 {
		return "", "", false
	}
	local, offset = strings.Replace(s[:19], " ", "T", 1), s[19:]
	if _, err := time.Parse("2006-01-02T15:04:05", local); err != nil {
		return "", "", false
	}
	if strings.HasPrefix(offset, ".") { // fractional seconds
		offset = strings.TrimLeft(offset[1:], "0123456789")
	}
	switch {
	case offset == "", offset == "Z":
	case len(offset) == 6 && (offset[0] == '+' || offset[0] == '-') && offset[3] == ':':
	default:
		return "", "", false
	}
	return local, offset, true
}

func hashID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:8])
}

// build lists entries, applies the optional index and pairs live photos.
func (o *offline) build(ctx context.Context) error {
	ents, warns, err := o.be.entries(ctx)
	if err != nil {
		return err
	}
	o.warnings = append(o.warnings, warns...)
	o.caps = model.Capabilities{CaptureTime: true, Location: true, Range: o.rangeOK}

	byRel := map[string]entry{}
	for _, e := range ents {
		if e.ord == 0 {
			byRel[e.rel] = e
		}
	}
	used := map[string]bool{}

	var idx *indexFile
	if raw, err := o.be.readIndex(); err != nil {
		return fmt.Errorf("read %s: %w", IndexFileName, err)
	} else if raw != nil {
		idx = &indexFile{}
		if err := json.Unmarshal(raw, idx); err != nil {
			return fmt.Errorf("parse %s: %w", IndexFileName, err)
		}
	}

	if idx != nil {
		if idx.Albums != nil {
			o.caps.Albums = true
		}
		albumIDs := map[string]bool{}
		for _, a := range idx.Albums {
			if a.ID == "" {
				o.warnings = append(o.warnings, fmt.Sprintf("%s: album %q without id ignored", IndexFileName, a.Name))
				continue
			}
			albumIDs[a.ID] = true
			o.albums = append(o.albums, model.Album{ID: a.ID, Name: a.Name})
		}
		for _, ia := range idx.Assets {
			if err := ctx.Err(); err != nil {
				return err
			}
			a, ok := o.fromIndex(ctx, ia, byRel, used, albumIDs)
			if ok {
				o.assets = append(o.assets, a)
			}
		}
	}

	// Remaining media files become plain assets; same-stem photo+video pairs are live photos.
	type group struct{ photos, videos []entry }
	groups := map[string]*group{}
	var order []string
	for _, e := range ents {
		if used[e.idKey()] || e.rel == IndexFileName {
			continue
		}
		t := MediaType(e.rel)
		if t == "" {
			continue
		}
		dir, base := path.Split(e.rel)
		k := dir + strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
		if e.ord > 0 {
			k += "#" + strconv.Itoa(e.ord)
		}
		g := groups[k]
		if g == nil {
			g = &group{}
			groups[k] = g
			order = append(order, k)
		}
		if t == model.TypePhoto {
			g.photos = append(g.photos, e)
		} else {
			g.videos = append(g.videos, e)
		}
	}
	for _, k := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		g := groups[k]
		if len(g.photos) == 1 && len(g.videos) == 1 {
			a := o.plainAsset(ctx, g.photos[0], model.TypePhoto)
			a.Live = model.Bool(true)
			a.Resources = append(a.Resources, o.resource(g.videos[0], model.RoleLiveVideo, ""))
			o.caps.Live = true
			o.assets = append(o.assets, a)
			continue
		}
		for _, e := range g.photos {
			o.assets = append(o.assets, o.plainAsset(ctx, e, model.TypePhoto))
		}
		for _, e := range g.videos {
			o.assets = append(o.assets, o.plainAsset(ctx, e, model.TypeVideo))
		}
	}

	sort.SliceStable(o.assets, func(i, j int) bool { return o.assets[i].ID < o.assets[j].ID })
	o.byID = map[string]int{}
	dedup := o.assets[:0]
	for _, a := range o.assets {
		if _, dup := o.byID[a.ID]; dup {
			o.warnings = append(o.warnings, fmt.Sprintf("duplicate asset id %s ignored", a.ID))
			continue
		}
		o.byID[a.ID] = len(dedup)
		dedup = append(dedup, a)
	}
	o.assets = dedup
	return nil
}

func (o *offline) resource(e entry, role, quality string) model.Resource {
	if quality == "" {
		quality = model.QualityUnknown
	}
	return model.Resource{
		Role: role, Name: path.Base(e.rel), Size: e.size, Quality: quality,
		Version: e.version, SourceKey: o.key, Locator: e.locator,
	}
}

func (o *offline) mediaMeta(ctx context.Context, e entry) (local, off string, lat, lon *float64, info *model.EXIF) {
	var tags model.EXIF
	if isJPEG(e.rel) {
		if rc, err := o.be.open(ctx, e.locator, 0); err == nil {
			local, off, lat, lon = exifMeta(rc, &tags)
			rc.Close()
		}
	}
	if ext := strings.ToLower(path.Ext(e.rel)); (ext == ".heic" || ext == ".heif") && e.size > 0 {
		fetch := func(start, length int64) ([]byte, error) {
			rc, err := o.be.open(ctx, e.locator, start)
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			data := make([]byte, length)
			_, err = io.ReadFull(rc, data)
			return data, err
		}
		head, err := fetch(0, min(e.size, MetadataWindow))
		if err == nil {
			local, off, lat, lon, err = readHEIFInfo(head, e.size, fetch, &tags)
		}
		if err != nil {
			o.warnings = append(o.warnings, fmt.Sprintf("HEIF metadata %s: %v", e.rel, err))
		}
	}
	if local == "" {
		local = timeFromName(e.rel)
	}
	if tags != (model.EXIF{}) {
		info = &tags
	}
	return local, off, lat, lon, info
}

func (o *offline) plainAsset(ctx context.Context, e entry, typ string) model.Asset {
	local, off, lat, lon, info := o.mediaMeta(ctx, e)
	return model.Asset{
		EXIF: info, ID: hashID(o.key, e.idKey()), Name: path.Base(e.rel), Type: typ,
		TakenLocal: local, TakenOffset: off, Latitude: lat, Longitude: lon, SourceKey: o.key,
		Resources: []model.Resource{o.resource(e, model.RoleOriginal, "")},
	}
}

func (o *offline) fromIndex(ctx context.Context, ia indexAsset, byRel map[string]entry, used map[string]bool, albumIDs map[string]bool) (model.Asset, bool) {
	type spec struct{ role, path, quality, sha string }
	var specs []spec
	if len(ia.Resources) == 0 && ia.Path != "" {
		specs = append(specs, spec{model.RoleOriginal, ia.Path, "", ""})
	}
	for _, r := range ia.Resources {
		role := r.Role
		if role == "" {
			role = model.RoleOriginal
		}
		specs = append(specs, spec{role, r.Path, r.Quality, r.SHA256})
	}
	a := model.Asset{
		ID: ia.ID, Type: ia.Type, Latitude: ia.Latitude, Longitude: ia.Longitude,
		Favorite: ia.Favorite, Edited: ia.Edited, Live: ia.Live,
		Screenshot: ia.Screenshot, HasRaw: ia.HasRaw, Title: ia.Title, Description: ia.Description,
		Keywords: ia.Keywords, Persons: ia.Persons, Places: ia.Places, Labels: ia.Labels,
		SourceKey: o.key,
	}
	entryOf := map[string]entry{} // resource locator -> entry
	for _, s := range specs {
		e, ok := byRel[strings.TrimPrefix(s.path, "/")]
		if !ok {
			o.warnings = append(o.warnings, fmt.Sprintf("%s: asset %s: file %q not found", IndexFileName, ia.ID, s.path))
			continue
		}
		if used[e.idKey()] {
			o.warnings = append(o.warnings, fmt.Sprintf("%s: asset %s: file %q already used", IndexFileName, ia.ID, s.path))
			continue
		}
		dupRole := false
		for _, r := range a.Resources {
			dupRole = dupRole || r.Role == s.role
		}
		if dupRole {
			o.warnings = append(o.warnings, fmt.Sprintf("%s: asset %s: duplicate role %q ignored", IndexFileName, ia.ID, s.role))
			continue
		}
		used[e.idKey()] = true
		switch s.quality {
		case "", model.QualityOriginal, model.QualityEdited, model.QualityPreview, model.QualityUnknown:
		default:
			s.quality = model.QualityUnknown
		}
		if s.quality != "" {
			o.caps.Quality = true
		}
		r := o.resource(e, s.role, s.quality)
		if len(s.sha) == 64 {
			r.SHA256 = strings.ToLower(s.sha)
			o.caps.Digest = true
		}
		a.Resources = append(a.Resources, r)
		entryOf[r.Locator] = e
	}
	if len(a.Resources) == 0 {
		return a, false
	}
	sort.SliceStable(a.Resources, func(i, j int) bool {
		return model.RoleOrder(a.Resources[i].Role) < model.RoleOrder(a.Resources[j].Role)
	})
	a.Name = a.Primary().Name
	pe := entryOf[a.Primary().Locator]
	primary := &pe
	if a.ID == "" {
		a.ID = hashID(o.key, primary.idKey())
	}
	if a.Type != model.TypePhoto && a.Type != model.TypeVideo {
		a.Type = MediaType(primary.rel)
		if a.Type == "" {
			a.Type = model.TypePhoto
		}
	}
	if ia.Taken != "" {
		if l, off, ok := ParseTaken(ia.Taken); ok {
			a.TakenLocal, a.TakenOffset = l, off
		} else {
			o.warnings = append(o.warnings, fmt.Sprintf("%s: asset %s: invalid taken %q", IndexFileName, ia.ID, ia.Taken))
		}
	}
	if a.Type == model.TypePhoto || a.TakenLocal == "" || (a.Latitude == nil && a.Longitude == nil) {
		l, off, lat, lon, info := o.mediaMeta(ctx, *primary)
		a.EXIF = info
		if a.TakenLocal == "" {
			a.TakenLocal, a.TakenOffset = l, off
		}
		if a.Latitude == nil && a.Longitude == nil {
			a.Latitude, a.Longitude = lat, lon
		}
	}
	for _, id := range ia.Albums {
		if albumIDs[id] {
			a.AlbumIDs = append(a.AlbumIDs, id)
		} else {
			o.warnings = append(o.warnings, fmt.Sprintf("%s: asset %s: unknown album %q", IndexFileName, ia.ID, id))
		}
	}
	c := &o.caps
	c.Favorite = c.Favorite || a.Favorite != nil
	c.Edited = c.Edited || a.Edited != nil
	c.Live = c.Live || a.Live != nil
	c.Screenshot = c.Screenshot || a.Screenshot != nil
	c.HasRaw = c.HasRaw || a.HasRaw != nil
	c.Title = c.Title || a.Title != nil
	c.Description = c.Description || a.Description != nil
	c.Keywords = c.Keywords || a.Keywords != nil
	c.Persons = c.Persons || a.Persons != nil
	c.Places = c.Places || a.Places != nil
	c.Labels = c.Labels || a.Labels != nil
	return a, true
}
