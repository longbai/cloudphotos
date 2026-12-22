package oppo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

// webClient keeps browser credentials and short-lived URLs out of the index.
type webClient interface {
	Key() string
	Save(string) error
	List(context.Context, string, string, string) (Page, error)
	Preview(context.Context, Ref, bool) ([]byte, error)
	ReadRange(context.Context, Ref, int64, int64) ([]byte, int64, error)
	Download(context.Context, Ref) (io.ReadCloser, error)
	Close() error
}

type CloudClient struct {
	webClient
	albums    map[string][]string
	resources map[string]model.Resource
	pages     map[string]bool
}

func pageCursor(p Page, seen map[string]bool) (string, error) {
	if p.More == nil {
		return "", errors.New("OPPO response missing pagination status")
	}
	if !*p.More {
		return "", nil
	}
	if p.Next == "" || seen[p.Next] {
		return "", errors.New("OPPO pagination stalled")
	}
	seen[p.Next] = true
	return p.Next, nil
}

func (o *CloudClient) Warnings() []string { return nil }

func (o *CloudClient) Capabilities(context.Context) (model.Capabilities, error) {
	return model.Capabilities{Albums: true, CaptureTime: true, Quality: true}, nil
}

func (o *CloudClient) ListAlbums(ctx context.Context) ([]model.Album, error) {
	o.albums = map[string][]string{}
	var albums []model.Album
	seen := map[string]bool{"0": true}
	for cursor := ""; ; {
		p, err := o.List(ctx, "albums", cursor, "")
		if err != nil {
			return nil, err
		}
		if p.Albums == nil {
			return nil, errors.New("OPPO album list unavailable")
		}
		for _, a := range p.Albums {
			if a.ID == "" || a.Name == "" {
				return nil, errors.New("OPPO invalid album")
			}
			members := map[string]bool{}
			for pos := ""; ; {
				page, err := o.List(ctx, "members", pos, a.ID)
				if err != nil {
					return nil, err
				}
				if page.Items == nil {
					return nil, errors.New("OPPO missing album members")
				}
				for _, m := range page.Items {
					if m.ID == "" {
						return nil, errors.New("OPPO missing album member ID")
					}
					o.albums[m.ID] = append(o.albums[m.ID], a.ID)
				}
				next, err := pageCursor(page, members)
				if err != nil {
					return nil, err
				}
				if next == "" {
					break
				}
				pos = next
			}
			albums = append(albums, model.Album{ID: a.ID, Name: a.Name})
		}
		next, err := pageCursor(p, seen)
		if err != nil {
			return nil, err
		}
		if next == "" {
			return albums, nil
		}
		cursor = next
	}
}

func (o *CloudClient) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	if cursor == "" {
		o.resources = map[string]model.Resource{}
		o.pages = map[string]bool{}
	}
	p, err := o.List(ctx, "photos", cursor, "")
	if err != nil {
		return nil, "", err
	}
	if p.Items == nil {
		return nil, "", errors.New("OPPO missing photo list")
	}
	next, err := pageCursor(p, o.pages)
	if err != nil {
		return nil, "", err
	}
	var out []model.Asset
	for _, f := range p.Items {
		if f.ID == "" || f.File == "" || f.Media != 1 && f.Media != 3 {
			return nil, "", errors.New("OPPO invalid media record")
		}
		if _, ok := o.resources[f.ID]; ok {
			continue
		}
		kind, ext := model.TypePhoto, ".jpg"
		if f.Media == 3 {
			kind, ext = model.TypeVideo, ".mp4"
		}
		if f.Name == "" {
			f.Name = "IMG" + f.ID + ext
		}
		if !source.ValidRel(f.Name) {
			return nil, "", errors.New("OPPO unsafe media name")
		}
		ref, _ := json.Marshal(f.Ref)
		r := model.Resource{Name: f.Name, Size: -1, SourceKey: o.Key(), Version: f.File, Locator: string(ref), Role: model.RoleOriginal, Quality: model.QualityOriginal}
		if f.Size != nil {
			r.Size = *f.Size
		}
		o.resources[f.ID] = r
		a := model.Asset{ID: f.ID, Name: f.Name, Type: kind, SourceKey: o.Key(), Resources: []model.Resource{r}, AlbumIDs: o.albums[f.ID]}
		if f.Taken != nil && *f.Taken > 0 {
			t := time.UnixMilli(*f.Taken)
			if *f.Taken < 1e11 {
				t = time.Unix(*f.Taken, 0)
			}
			a.TakenLocal = t.Format("2006-01-02T15:04:05")
			a.TakenOffset = t.Format("Z07:00")
		} else if _, err := time.Parse(time.DateOnly, f.Date); err == nil {
			a.TakenLocal = f.Date + "T00:00:00"
		}
		lat, e1 := strconv.ParseFloat(f.Lat.String(), 64)
		lon, e2 := strconv.ParseFloat(f.Lon.String(), 64)
		if e1 == nil && e2 == nil && source.ValidGPS(&lat, &lon) {
			a.Latitude = &lat
			a.Longitude = &lon
		}
		out = append(out, a)
	}
	return out, next, nil
}

func (o *CloudClient) ListResources(_ context.Context, id string) ([]model.Resource, error) {
	r, ok := o.resources[id]
	if !ok {
		return nil, source.ErrNotFound
	}
	return []model.Resource{r}, nil
}

func (o *CloudClient) ref(r model.Resource) (Ref, error) {
	var ref Ref
	if r.SourceKey != o.Key() || json.Unmarshal([]byte(r.Locator), &ref) != nil || ref.ID == "" || ref.File == "" || ref.File != r.Version || ref.Name != r.Name {
		return ref, errors.New("OPPO resource mismatch; rescan this profile")
	}
	return ref, nil
}

func (o *CloudClient) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	if offset != 0 {
		return nil, errors.New("OPPO does not support range downloads")
	}
	ref, err := o.ref(r)
	if err != nil {
		return nil, err
	}
	return o.Download(ctx, ref)
}

func (o *CloudClient) Previews(ctx context.Context, rs []model.Resource, large bool) ([]cloud.Preview, error) {

	out := make([]cloud.Preview, len(rs))
	for i, r := range rs {
		ref, err := o.ref(r)
		if err != nil {
			return nil, err
		}
		p := &out[i]
		if p.Data, p.Err = o.Preview(ctx, ref, large); p.Err == nil {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(p.Data))
			if err != nil || int64(cfg.Width)*int64(cfg.Height) > 32e6 {
				p.Err = fmt.Errorf("invalid OPPO JPEG preview")
			} else {
				_, p.Err = jpeg.Decode(bytes.NewReader(p.Data))
			}
		}
	}
	return out, nil
}

func (o *CloudClient) ReadMetadataBatch(ctx context.Context, rs []model.Resource, workers int) []source.MetadataReading {
	out := make([]source.MetadataReading, len(rs))
	jobs := make(chan int, len(rs))
	for i := range rs {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(len(rs), max(1, min(workers, 12))) {
		wg.Go(func() {
			for i := range jobs {
				out[i] = o.metadata(ctx, rs[i])
				if errors.Is(out[i].Err, ErrLogin) {
					out[i].Err = apperr.Wrap(apperr.Login, out[i].Err)
				}
			}
		})
	}
	wg.Wait()
	return out
}

func (o *CloudClient) metadata(ctx context.Context, r model.Resource) (x source.MetadataReading) {
	ref, err := o.ref(r)
	if err != nil {
		return source.MetadataReading{Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var prefix []byte
	if r.Size <= 0 {
		prefix, r.Size, err = o.ReadRange(ctx, ref, 0, source.MetadataWindow)
		if err != nil {
			return source.MetadataReading{Err: err}
		}
		if r.Size <= 0 {
			if ref.Media == 3 || len(prefix) == 0 {
				return source.MetadataReading{Err: errors.New("unknown OPPO media size")}
			}
			r.Size = int64(len(prefix))
		}
	}
	fetch := func(start, n int64) ([]byte, error) {
		if start+n <= int64(len(prefix)) {
			return prefix[start : start+n], nil
		}
		b, size, err := o.ReadRange(ctx, ref, start, n)
		if err == nil && (int64(len(b)) != n || size >= 0 && size != r.Size) {
			err = errors.New("OPPO media size changed during scan")
		}
		return b, err
	}
	var tags model.EXIF
	x.Lat, x.Lon, x.Err = source.ReadMetadata(r, fetch, &tags)
	if tags != (model.EXIF{}) {
		x.EXIF = &tags
	}
	return x
}

var _ source.IndexedClient = (*CloudClient)(nil)
