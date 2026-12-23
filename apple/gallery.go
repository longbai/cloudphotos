package apple

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

const ckPhotosPrefix = "/database/1/com.apple.photos.cloud/production/private"

type gallery struct {
	session     session
	key         string
	http        *http.Client
	media       *http.Client
	closeIdle   func()
	closeMedia  func()
	mu          sync.Mutex
	resources   map[string]model.Resource
	albums      map[string][]string
	seenMarkers map[string]bool
	seenInScan  map[string]bool
}

var _ source.IndexedClient = (*gallery)(nil)

func newGallery(s session, rt http.RoundTripper) (*gallery, error) {
	if !s.valid() {
		return nil, apperr.New(apperr.Login, "invalid iCloud session; run 'apple auth login'")
	}
	jar, _ := cookiejar.New(nil)
	ckOrigin, err := url.Parse(s.CKURL + "/")
	if err != nil || !trustedHost(ckOrigin) {
		return nil, errors.New("invalid CloudKit endpoint")
	}
	jar.SetCookies(ckOrigin, s.Cookies)
	if s.SetupURL != "" {
		if su, e := url.Parse(s.SetupURL + "/"); e == nil && trustedHost(su) {
			jar.SetCookies(su, s.Cookies)
		}
	}
	tr, closeIdle := cloud.CloneTransport(rt, 45*time.Second)
	mtr, closeMedia := cloud.CloneTransport(rt, 45*time.Second)
	return &gallery{
		session:    s,
		key:        s.key(),
		closeIdle:  closeIdle,
		closeMedia: closeMedia,
		http: &http.Client{
			Transport: tr,
			Jar:       jar,
			Timeout:   45 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 || !trustedHost(req.URL) {
					return errors.New("unexpected CloudKit redirect")
				}
				return nil
			},
		},
		media: &http.Client{
			Transport: mtr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 || !trustedHost(req.URL) {
					return errors.New("unexpected iCloud media redirect")
				}
				req.Header.Del("Cookie")
				req.Header.Del("Referer")
				return nil
			},
		},
	}, nil
}

func (g *gallery) Key() string { return g.key }

func (g *gallery) Close() error {
	if g.closeIdle != nil {
		g.closeIdle()
	}
	if g.closeMedia != nil {
		g.closeMedia()
	}
	return nil
}

func (g *gallery) Warnings() []string { return nil }

func (g *gallery) Capabilities(context.Context) (model.Capabilities, error) {
	return model.Capabilities{
		Albums:      true,
		CaptureTime: true,
		Favorite:    true,
		Location:    true,
		Places:      true,
		Range:       true,
		Quality:     true,
	}, nil
}

func (g *gallery) ckQuery(ctx context.Context, payload map[string]any, dst any) error {
	return g.ckRecords(ctx, "query", payload, dst)
}

func (g *gallery) ckRecords(ctx context.Context, operation string, payload map[string]any, dst any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	rawURL := strings.TrimRight(g.session.CKURL, "/") + ckPhotosPrefix + "/records/" + operation + "?remapEnums=true&getCurrentSyncToken=true"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil || !trustedHost(req.URL) {
		return errors.New("invalid CloudKit query URL")
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Accept", "application/json")
	webHeaders(req.Header, g.session.SetupURL)
	resp, err := g.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &cloud.TempError{Msg: "iCloud CloudKit request failed"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return apperr.New(apperr.Login, "iCloud session expired or unauthorized (HTTP %d); run 'apple auth login'", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return &cloud.TempError{
			Msg:        fmt.Sprintf("iCloud CloudKit HTTP %d", resp.StatusCode),
			RetryDelay: cloud.ParseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("iCloud CloudKit HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return &cloud.TempError{Msg: "incomplete iCloud CloudKit response"}
	}
	if json.Unmarshal(data, dst) != nil {
		return errors.New("invalid iCloud CloudKit response")
	}
	return nil
}

func (g *gallery) check(ctx context.Context) error {
	var resp struct {
		Zones []json.RawMessage `json:"zones"`
	}
	rawURL := strings.TrimRight(g.session.CKURL, "/") + ckPhotosPrefix + "/zones/list"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil || !trustedHost(req.URL) {
		return errors.New("invalid CloudKit zones URL")
	}
	req.Header.Set("Accept", "application/json")
	webHeaders(req.Header, g.session.SetupURL)
	r, err := g.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("iCloud session check failed")
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusUnauthorized || r.StatusCode == http.StatusForbidden {
		return apperr.New(apperr.Login, "iCloud session expired; run 'apple auth login'")
	}
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("iCloud session check HTTP %d", r.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil || json.Unmarshal(data, &resp) != nil || resp.Zones == nil {
		return errors.New("invalid iCloud zones response")
	}
	return nil
}

type ckField struct {
	Value json.RawMessage `json:"value"`
}

type ckRecord struct {
	RecordName      string             `json:"recordName"`
	RecordType      string             `json:"recordType"`
	RecordChangeTag string             `json:"recordChangeTag"`
	Fields          map[string]ckField `json:"fields"`
}

type ckResource struct {
	DownloadURL string `json:"downloadURL"`
	Size        int64  `json:"size"`
}

type ckQueryResp struct {
	Records            []ckRecord `json:"records"`
	ContinuationMarker string     `json:"continuationMarker"`
}

func (r ckRecord) str(name string) string {
	f, ok := r.Fields[name]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(f.Value, &s) == nil {
		return s
	}
	return ""
}

func (r ckRecord) masterID() string {
	var ref struct {
		RecordName string `json:"recordName"`
	}
	if json.Unmarshal(r.Fields["masterRef"].Value, &ref) == nil {
		return ref.RecordName
	}
	return r.str("masterRef")
}

func (r ckRecord) int64(name string) (int64, bool) {
	f, ok := r.Fields[name]
	if !ok {
		return 0, false
	}
	var n int64
	if json.Unmarshal(f.Value, &n) == nil {
		return n, true
	}
	return 0, false
}

func (r ckRecord) resource(name string) (ckResource, bool) {
	f, ok := r.Fields[name]
	if !ok {
		return ckResource{}, false
	}
	var res ckResource
	if json.Unmarshal(f.Value, &res) == nil && res.DownloadURL != "" {
		return res, true
	}
	return ckResource{}, false
}

func (r ckRecord) decodedString(name string) string {
	raw := r.str(name)
	if raw == "" {
		return ""
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) > 0 {
		return string(b)
	}
	return raw
}

func (r ckRecord) gps() (*float64, *float64) {
	f, ok := r.Fields["locationEnc"]
	if !ok {
		return nil, nil
	}
	var enc string
	if json.Unmarshal(f.Value, &enc) != nil || enc == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, nil
	}
	var coords struct {
		Lat *float64 `json:"lat"`
		Lon *float64 `json:"lon"`
	}
	if json.Unmarshal(raw, &coords) == nil && source.ValidGPS(coords.Lat, coords.Lon) {
		return coords.Lat, coords.Lon
	}
	return nil, nil
}

func (g *gallery) ListAlbums(ctx context.Context) ([]model.Album, error) {
	var albums []model.Album
	seen := map[string]bool{}
	seenMarkers := map[string]bool{}
	marker := ""
	for {
		payload := map[string]any{
			"zoneID": map[string]string{"zoneName": "PrimarySync"},
			"query":  map[string]any{"recordType": "CPLAlbumByPositionLive"},
		}
		if marker != "" {
			payload["continuationMarker"] = marker
		}
		var resp ckQueryResp
		if err := g.ckQuery(ctx, payload, &resp); err != nil {
			return nil, err
		}
		for _, rec := range resp.Records {
			if rec.RecordName == "" || seen[rec.RecordName] {
				continue
			}
			seen[rec.RecordName] = true
			name := rec.decodedString("albumNameEnc")
			if name == "" {
				name = rec.RecordName
			}
			albums = append(albums, model.Album{ID: rec.RecordName, Name: name})
		}
		if resp.ContinuationMarker == "" {
			break
		}
		if seenMarkers[resp.ContinuationMarker] {
			return nil, errors.New("iCloud album pagination stalled")
		}
		seenMarkers[resp.ContinuationMarker] = true
		marker = resp.ContinuationMarker
	}
	return albums, nil
}

func (g *gallery) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	g.mu.Lock()
	if cursor == "" {
		g.resources = make(map[string]model.Resource)
		g.albums = make(map[string][]string)
		g.seenMarkers = make(map[string]bool)
		g.seenInScan = make(map[string]bool)
	}
	g.mu.Unlock()

	payload := map[string]any{
		"zoneID": map[string]string{"zoneName": "PrimarySync"},
		"query":  map[string]any{"recordType": "CPLAssetAndMasterByAssetDateWithoutHiddenOrDeleted"},
	}
	if cursor != "" {
		payload["continuationMarker"] = cursor
	}
	var resp ckQueryResp
	if err := g.ckQuery(ctx, payload, &resp); err != nil {
		return nil, "", err
	}

	masters := map[string]ckRecord{}
	for _, rec := range resp.Records {
		if rec.RecordType == "CPLMaster" {
			masters[rec.RecordName] = rec
		}
	}

	var out []model.Asset
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, rec := range resp.Records {
		if rec.RecordType != "CPLAsset" || rec.RecordName == "" {
			continue
		}
		if g.seenInScan[rec.RecordName] {
			continue
		}
		g.seenInScan[rec.RecordName] = true
		master := rec
		if masterRef := rec.masterID(); masterRef != "" {
			if m, ok := masters[masterRef]; ok {
				master = m
			}
		}
		name := master.decodedString("filenameEnc")
		if name == "" {
			name = rec.decodedString("filenameEnc")
		}
		if name == "" {
			name = rec.RecordName + ".jpg"
		}
		if !source.ValidRel(name) || path.Base(name) != name {
			return nil, "", errors.New("invalid iCloud media filename")
		}
		kind := source.MediaType(name)
		if kind == "" {
			if strings.Contains(strings.ToLower(master.str("itemType")), "movie") || strings.Contains(strings.ToLower(master.str("itemType")), "video") {
				kind = model.TypeVideo
			} else {
				kind = model.TypePhoto
			}
		}
		orig, ok := master.resource("resOriginalRes")
		if !ok {
			orig, ok = rec.resource("resOriginalRes")
		}
		if !ok {
			continue
		}
		version := master.RecordChangeTag
		if version == "" {
			version = rec.RecordChangeTag
		}
		r := model.Resource{
			Role:      model.RoleOriginal,
			Name:      name,
			Size:      orig.Size,
			Quality:   model.QualityOriginal,
			SourceKey: g.key,
			Version:   version,
			Locator:   rec.RecordName,
		}
		g.resources[rec.RecordName] = r
		a := model.Asset{
			ID:        rec.RecordName,
			Name:      name,
			Type:      kind,
			SourceKey: g.key,
			Resources: []model.Resource{r},
		}
		if ms, ok := rec.int64("assetDate"); ok && ms > 0 {
			dt := time.UnixMilli(ms).In(time.Local)
			a.TakenLocal = dt.Format("2006-01-02T15:04:05")
			a.TakenOffset = dt.Format("-07:00")
		}
		if fav, ok := rec.int64("isFavorite"); ok {
			b := fav != 0
			a.Favorite = &b
		}
		if lat, lon := rec.gps(); lat != nil && lon != nil {
			a.Latitude, a.Longitude = lat, lon
		}
		out = append(out, a)
	}

	next := resp.ContinuationMarker
	if next != "" {
		if g.seenMarkers[next] {
			return nil, "", errors.New("iCloud asset pagination stalled")
		}
		g.seenMarkers[next] = true
	}
	return out, next, nil
}

func (g *gallery) ListResources(_ context.Context, id string) ([]model.Resource, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.resources[id]
	if !ok {
		return nil, source.ErrNotFound
	}
	return []model.Resource{r}, nil
}
