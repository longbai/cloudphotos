package xiaomi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

type gallery struct {
	*client
	key           string
	media         *http.Client
	closeIdle     func()
	albums        []model.Album
	current, page int
	resources     map[string]model.Resource
	albumIDs      map[string][]string
	seenInAlbum   map[string]bool
	pageStarts    map[string]bool
	links         map[string]thumbnails
	fetchedPages  map[string]bool
}

var _ source.IndexedClient = (*gallery)(nil)

func (g *gallery) Key() string { return g.key }
func (g *gallery) Close() error {
	if g.closeIdle != nil {
		g.closeIdle()
	}
	return nil
}
func (g *gallery) Warnings() []string { return nil }
func (g *gallery) Capabilities(context.Context) (model.Capabilities, error) {
	return model.Capabilities{Albums: true, CaptureTime: true, Location: true, Places: true, Range: true, Quality: true}, nil
}

func (g *gallery) api(ctx context.Context, endpoint string, params url.Values, dst any) error {
	if params == nil {
		params = url.Values{}
	}
	params.Set("ts", millis())
	var res struct {
		Code *int
		Data json.RawMessage
	}
	if err := g.get(ctx, cloud+"/gallery/"+endpoint+"?"+params.Encode(), &res); err != nil {
		return err
	}
	if res.Code == nil {
		return errors.New("Xiaomi Cloud gallery response missing status")
	}
	switch *res.Code {
	case 0:
	case 401, 40101:
		return apperr.New(apperr.Login, "Xiaomi Cloud session expired; run 'xiaomi auth login' again")
	default:
		return fmt.Errorf("Xiaomi Cloud gallery %s failed (code %d)", endpoint, *res.Code)
	}
	if json.Unmarshal(res.Data, dst) != nil {
		return fmt.Errorf("invalid Xiaomi Cloud gallery %s response", endpoint)
	}
	return nil
}

func validID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0
}

func (g *gallery) ListAlbums(ctx context.Context) ([]model.Album, error) {
	var data struct {
		Albums []struct {
			AlbumID         json.Number
			Name            string
			TotalImageCount int
		}
	}
	if err := g.api(ctx, "album/full", nil, &data); err != nil {
		return nil, err
	}
	if data.Albums == nil {
		return nil, errors.New("incomplete Xiaomi Cloud album list")
	}
	g.current, g.page = 0, 0
	g.resources = make(map[string]model.Resource)
	g.albumIDs = make(map[string][]string)
	g.seenInAlbum = make(map[string]bool)
	g.pageStarts = make(map[string]bool)
	g.albums = nil
	seen := map[string]bool{}
	for _, v := range data.Albums {
		id := v.AlbumID.String()
		if !validID(id) || seen[id] {
			return nil, errors.New("invalid or duplicate Xiaomi album ID")
		}
		seen[id] = true
		if v.Name == "" {
			v.Name = "Album " + id
		}
		g.albums = append(g.albums, model.Album{ID: id, Name: v.Name, Count: v.TotalImageCount})
	}
	return g.albums, nil
}

type thumb struct {
	IsURL bool
	Data  string
}
type thumbnails struct {
	Small thumb `json:"thumbnailInfo"`
	Large thumb `json:"bigThumbnailInfo"`
}
type entry struct {
	ID                   json.Number
	FileName, Type, SHA1 string
	Size                 int64
	DateTaken            int64
	Tag                  json.Number
	ExifInfo             struct{ DateTime, GPSLatitude, GPSLatitudeRef, GPSLongitude, GPSLongitudeRef string }
	thumbnails
}
type mediaPage struct {
	IsLastPage *bool
	Galleries  []entry
}

func (g *gallery) list(ctx context.Context, album string, page int) (mediaPage, error) {
	var data mediaPage
	q := url.Values{"albumId": {album}, "pageNum": {strconv.Itoa(page)}, "pageSize": {"100"}}
	if err := g.api(ctx, "user/galleries", q, &data); err != nil {
		return data, err
	}
	if data.IsLastPage == nil || data.Galleries == nil || len(data.Galleries) == 0 && !*data.IsLastPage {
		return data, errors.New("incomplete Xiaomi Cloud gallery page")
	}
	return data, nil
}

func (g *gallery) cursor() string {
	if g.current == 0 && g.page == 0 || g.current >= len(g.albums) {
		return ""
	}
	return fmt.Sprintf("%d/%d", g.current, g.page)
}

func (g *gallery) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	if cursor != g.cursor() || g.resources == nil || (g.current >= len(g.albums) && len(g.albums) > 0) {
		return nil, "", errors.New("invalid Xiaomi album cursor")
	}
	if g.current >= len(g.albums) {
		return nil, "", nil
	}
	album := g.albums[g.current].ID
	if g.page == 0 {
		g.seenInAlbum = make(map[string]bool)
		g.pageStarts = make(map[string]bool)
	}
	data, err := g.list(ctx, album, g.page)
	if err != nil {
		return nil, "", err
	}
	if len(data.Galleries) > 0 {
		startKey := album + ":" + data.Galleries[0].ID.String()
		if g.pageStarts[startKey] {
			return nil, "", errors.New("Xiaomi album pagination stalled")
		}
		g.pageStarts[startKey] = true
	}
	var out []model.Asset
	for _, v := range data.Galleries {
		id := v.ID.String()
		if !validID(id) || v.Size <= 0 || !source.ValidRel(v.FileName) || path.Base(v.FileName) != v.FileName {
			return nil, "", errors.New("invalid Xiaomi photo entry")
		}
		if g.seenInAlbum[id] {
			continue
		}
		g.seenInAlbum[id] = true
		kind := source.MediaType(v.FileName)
		if kind == "" {
			switch v.Type {
			case "image":
				kind = model.TypePhoto
			case "video":
				kind = model.TypeVideo
			default:
				return nil, "", errors.New("unsupported Xiaomi media type")
			}
		}
		version := v.SHA1
		if version == "" {
			version = v.Tag.String()
		}
		// Keep the page hint for preview lookups. Signed links never enter SQLite.
		r := model.Resource{Role: model.RoleOriginal, Name: v.FileName, Size: v.Size, Quality: model.QualityOriginal, SourceKey: g.key, Version: version, Locator: fmt.Sprintf("%s/%d/%s", album, g.page, id)}
		if existing, exists := g.resources[id]; exists {
			r = existing
		} else {
			g.resources[id] = r
		}
		if g.albumIDs == nil {
			g.albumIDs = make(map[string][]string)
		}
		g.albumIDs[id] = append(g.albumIDs[id], album)
		a := model.Asset{ID: id, Name: r.Name, Type: kind, SourceKey: g.key, AlbumIDs: append([]string(nil), g.albumIDs[id]...), Resources: []model.Resource{r}}
		x := v.ExifInfo
		if dt, e := time.Parse("2006:01:02 15:04:05", x.DateTime); e == nil {
			a.TakenLocal = dt.Format("2006-01-02T15:04:05")
		} else if v.DateTaken > 0 {
			dt := time.UnixMilli(v.DateTaken).In(time.Local)
			a.TakenLocal = dt.Format("2006-01-02T15:04:05")
			a.TakenOffset = dt.Format("-07:00")
		}
		lat, lon := coordinate(x.GPSLatitude, x.GPSLatitudeRef, "NS"), coordinate(x.GPSLongitude, x.GPSLongitudeRef, "EW")
		if source.ValidGPS(lat, lon) {
			a.Latitude, a.Longitude = lat, lon
		}
		out = append(out, a)
	}
	if *data.IsLastPage {
		g.current++
		g.page = 0
	} else {
		g.page++
	}
	return out, g.cursor(), nil
}

func coordinate(value, ref, refs string) *float64 {
	parts := strings.Split(value, ",")
	if len(parts) != 3 || len(ref) != 1 || !strings.Contains(refs, ref) {
		return nil
	}
	var result float64
	for i, p := range parts {
		a, b, ok := strings.Cut(strings.TrimSpace(p), "/")
		if !ok {
			return nil
		}
		n, e := strconv.ParseUint(a, 10, 64)
		d, f := strconv.ParseUint(b, 10, 64)
		if e != nil || f != nil || d == 0 {
			return nil
		}
		unit := float64(n) / float64(d)
		if i > 0 && unit >= 60 {
			return nil
		}
		result += unit / []float64{1, 60, 3600}[i]
	}
	if ref[0] == refs[1] {
		result = -result
	}
	return &result
}

func (g *gallery) ListResources(_ context.Context, id string) ([]model.Resource, error) {
	r, ok := g.resources[id]
	if !ok {
		return nil, source.ErrNotFound
	}
	return []model.Resource{r}, nil
}
