package source

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/internal/browserhttp"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

// CloudEndpoints holds the Huawei Mobile Cloud private web gallery API paths.
// Defaults correspond to cloud.huawei.com's web gallery private API and may be
// overridden in tests or when Huawei rotates web paths.
type CloudEndpoints struct {
	IDBaseURL   string
	UserInfo    string
	Stats       string
	Details     string
	PreProcess  string
	AlbumList   string
	PhotoList   string
	DownloadURL string
	QRStart     string
	QRPoll      string
	QRExchange  string
}

// DefaultCloudEndpoints returns the standard Huawei Cloud web gallery endpoints.
func DefaultCloudEndpoints() CloudEndpoints {
	return CloudEndpoints{
		UserInfo:    homePath,
		Stats:       "/album/galleryStatInfo",
		Details:     "/album/queryCloudFileName",
		PreProcess:  "/proxyserver/driveFileProxy/preProcess",
		AlbumList:   "/album/queryAlbumInfo",
		PhotoList:   "/album/getSimpleFile",
		DownloadURL: "/album/getSingleUrl",
		QRStart:     "/DimensionalCode/getqrInfo",
		QRPoll:      "/DimensionalCode/async",
		QRExchange:  "/CAS/IDM_W/ajaxHandler/codeRemoteLogin",
	}
}

// CloudClient talks to Huawei Mobile Cloud's private web gallery API using a
// user-authenticated session (Cookie + CSRFToken).
type CloudClient struct {
	sessionMu sync.Mutex
	session   auth.Session
	endpoints CloudEndpoints
	http      *http.Client
	key       string
	warnings  []string
	caps      model.Capabilities
	galleryMu sync.Mutex
	gallery   *http.Client
	listing   *galleryListing
}

var _ source.RevisionClient = (*CloudClient)(nil)

// CloudUser is the masked user identity returned by VerifySession.
type CloudUser struct {
	UserID       string
	AccountLabel string
}

// NewCloud creates a Huawei Cloud private API source from a stored session.
func NewCloud(sess auth.Session, client *http.Client) *CloudClient {
	if client == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = 60 * time.Second
		client = &http.Client{Timeout: 60 * time.Second, Transport: tr}
	}
	if sess.BaseURL == "" {
		sess.BaseURL = auth.DefaultBaseURL
	}
	sess.BaseURL = strings.TrimRight(sess.BaseURL, "/")
	key := "cloud:" + auth.AccountHash(sess.AccountID)
	return &CloudClient{
		session:   sess,
		endpoints: DefaultCloudEndpoints(),
		http:      browserhttp.Client(client),
		key:       key,
		caps: model.Capabilities{
			Albums:      true,
			CaptureTime: true,
			Favorite:    true,
			Location:    true,
			Places:      true,
			Digest:      true,
			Range:       true,
			Quality:     true,
		},
	}
}

// SetEndpoints overrides the private API paths (useful for testing or M0 adaptation).
func (c *CloudClient) SetEndpoints(ep CloudEndpoints) { c.endpoints = ep }

func (c *CloudClient) Key() string        { return c.key }
func (c *CloudClient) Warnings() []string { return c.warnings }
func (c *CloudClient) Close() error       { return nil }

func (c *CloudClient) Capabilities(_ context.Context) (model.Capabilities, error) {
	return c.caps, nil
}

// cloudTempErr implements transfer.Temporary and transfer.RetryAfter.
type cloudTempErr struct {
	msg        string
	retryAfter time.Duration
}

func (e *cloudTempErr) Error() string             { return e.msg }
func (e *cloudTempErr) Temporary() bool           { return true }
func (e *cloudTempErr) RetryAfter() time.Duration { return e.retryAfter }

// Use one cookie jar for gallery requests. A download preparation can
// replace JSESSIONID, so its URL must be opened with this same jar.
func (c *CloudClient) initGallery(ctx context.Context) error {
	if c.gallery != nil {
		return nil
	}
	if _, err := c.VerifySession(ctx); err != nil {
		return err
	}
	u, err := url.Parse(c.session.BaseURL + "/")
	if err != nil {
		return err
	}
	jar, _ := cookiejar.New(nil)
	req := http.Request{Header: http.Header{"Cookie": {c.session.Cookie}}}
	jar.SetCookies(u, req.Cookies())
	c.gallery = c.withJar(jar)
	c.gallery.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	return nil
}

const maxRetryAfter = 2 * time.Minute

func parseRetryAfter(h string) time.Duration {
	if h == "" {
		return 0
	}
	if secs, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && secs > 0 {
		return min(time.Duration(secs)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(h); err == nil {
		if d := time.Until(t); d > 0 {
			return min(d, maxRetryAfter)
		}
	}
	return 0
}

// Only retry idempotent gallery reads here. Stream retries are owned by
// transfer.Fetch, which obtains a new download URL on each attempt.
func (c *CloudClient) postJSON(ctx context.Context, ep string, payload map[string]any, out any) error {
	for attempt := 0; ; attempt++ {
		err := c.galleryRequest(ctx, ep, payload, out)
		tmp, ok := err.(*cloudTempErr)
		if !ok || attempt >= 3 || ep == c.endpoints.PreProcess || ep == c.endpoints.DownloadURL {
			return err
		}
		delay := max(time.Second<<attempt, tmp.retryAfter)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (c *CloudClient) galleryRequest(ctx context.Context, ep string, payload map[string]any, out any) error {
	if err := c.initGallery(ctx); err != nil {
		return err
	}
	op := "04101"
	switch ep {
	case c.endpoints.Stats, c.endpoints.AlbumList:
		op = "04113"
	case c.endpoints.PhotoList:
		op = "04118"
	}
	trace := traceID(op)
	if ep != c.endpoints.PreProcess {
		payload["traceId"] = trace
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.session.BaseURL+ep, bytes.NewReader(body))
	if err != nil {
		return err
	}
	portalHeaders(req.Header, c.session.BaseURL)
	if ep == c.endpoints.PreProcess {
		req.Header.Set("x-hw-trace-id", trace)
	} else {
		req.Header.Set("Cache-Control", "no-cache")
	}
	if c.session.CSRFToken != "" {
		req.Header.Set("CSRFToken", c.session.CSRFToken)
	}
	resp, err := c.gallery.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &cloudTempErr{msg: fmt.Sprintf("cloud request %s failed", ep)}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return apperr.New(apperr.Login, "cloud session expired or unauthorized (HTTP %d); run 'auth login' with the same --profile", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return &cloudTempErr{
			msg:        fmt.Sprintf("cloud %s returned HTTP %d", ep, resp.StatusCode),
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("cloud %s returned HTTP %d", ep, resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if err != nil {
		return &cloudTempErr{msg: "interrupted response from " + ep}
	}
	if len(raw) > 32<<20 {
		return fmt.Errorf("oversized response from %s", ep)
	}
	var env struct {
		Code   json.RawMessage `json:"code"`
		Result json.RawMessage `json:"resultCode"`
	}
	if json.Unmarshal(raw, &env) != nil {
		if strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
			return apperr.New(apperr.Login, "cloud %s returned an HTML page; verify login", ep)
		}
		return &cloudTempErr{msg: fmt.Sprintf("invalid response from %s (HTTP %d, %d bytes)", ep, resp.StatusCode, len(raw))}
	}
	code := trimJSON(env.Code)
	if code == "" {
		code = trimJSON(env.Result)
	}
	switch code {
	case "0":
	case "401", "403", "1001", "40100001":
		return apperr.New(apperr.Login, "cloud session expired; run 'auth login' with the same --profile")
	case "429", "503":
		return &cloudTempErr{msg: "gallery rate limited"}
	default:
		if _, err := strconv.Atoi(code); err != nil {
			return fmt.Errorf("invalid result code from %s", ep)
		}
		return fmt.Errorf("cloud %s returned code %s", ep, code)
	}
	if token := resp.Header.Get("CSRFToken"); token != "" {
		c.session.CSRFToken = encodeShareToken(token)
		c.gallery.Jar.SetCookies(req.URL, []*http.Cookie{{Name: "shareToken", Value: c.session.CSRFToken, Path: "/", Secure: req.URL.Scheme == "https"}})
	}
	// Keep renewed root cookies from successful portal responses only.
	if cookie := jarCookieHeader(c.gallery.Jar, c.session.BaseURL+"/"); cookie != "" {
		c.sessionMu.Lock()
		if token := auth.ExtractCSRF(cookie); token != "" && token != auth.ExtractCSRF(c.session.Cookie) {
			c.session.CSRFToken = token
		}
		c.session.Cookie = cookie
		c.sessionMu.Unlock()
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode cloud %s response: %w", ep, err)
		}
	}
	return nil
}

// ListAlbums fetches all normal albums from Huawei Cloud Gallery.
func (c *CloudClient) ListAlbums(ctx context.Context) ([]model.Album, error) {
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	var resp struct {
		Cursor    string `json:"cursor"`
		AlbumList []struct {
			AlbumID   string `json:"albumId"`
			AlbumName string `json:"albumName"`
			PhotoNum  int    `json:"photoNum"`
		} `json:"albumList"`
	}
	if err := c.postJSON(ctx, c.endpoints.AlbumList, map[string]any{"language": "zh-cn", "isHash": false}, &resp); err != nil {
		return nil, err
	}
	if resp.Cursor != "" || resp.AlbumList == nil {
		return nil, fmt.Errorf("incomplete cloud album list")
	}
	out := make([]model.Album, 0, len(resp.AlbumList))
	for _, a := range resp.AlbumList {
		if a.AlbumID == "" {
			return nil, fmt.Errorf("album missing ID")
		}
		out = append(out, model.Album{ID: a.AlbumID, Name: a.AlbumName, Count: a.PhotoNum})
	}
	return out, nil
}

type cloudFile struct {
	OwnerAndUniqueID string      `json:"ownerAndUniqueId"`
	UniqueID         string      `json:"uniqueId"`
	FileName         string      `json:"fileName"`
	FileType         json.Number `json:"fileType"` // 1=photo, 4=video, 6=live photo (or string via MediaType)
	MediaType        string      `json:"mediaType"`
	ShotTime         string      `json:"shotTime"`
	CreateTime       int64       `json:"createTime"` // epoch ms fallback
	Latitude         *float64    `json:"latitude"`
	Longitude        *float64    `json:"longitude"`
	Country          string      `json:"country"`
	Province         string      `json:"province"`
	City             string      `json:"city"`
	Size             *int64      `json:"size"`
	SHA256           string      `json:"sha256"`
	Version          string      `json:"version"`
	Favorite         *bool       `json:"favorite"`
	Edited           *bool       `json:"edited"`
	Live             *bool       `json:"live"`
	Screenshot       *bool       `json:"screenshot"`
	HasRaw           *bool       `json:"hasRaw"`
	Title            *string     `json:"title"`
	Description      *string     `json:"description"`
	Keywords         []string    `json:"keywords"`
	Persons          []string    `json:"persons"`
	Places           []string    `json:"places"`
	Labels           []string    `json:"labels"`
	AlbumIDs         []string    `json:"albumIds"`
	AlbumID          string      `json:"albumId"`
}

func (c *CloudClient) galleryAsset(f cloudFile) model.Asset {
	id := f.UniqueID
	typ := strings.ToLower(f.MediaType)
	if typ != model.TypePhoto && typ != model.TypeVideo {
		if f.FileType == "4" {
			typ = model.TypeVideo
		} else {
			typ = model.TypePhoto
		}
	}
	var takenLocal, takenOffset string
	if f.ShotTime != "" {
		if l, off, ok := source.ParseTaken(f.ShotTime); ok {
			takenLocal, takenOffset = l, off
		}
	}
	if takenLocal == "" && f.CreateTime > 0 {
		takenLocal, takenOffset, _ = source.ParseTaken(time.UnixMilli(f.CreateTime).Local().Format(time.RFC3339))
	}
	albums := append([]string(nil), f.AlbumIDs...)
	if len(albums) == 0 && f.AlbumID != "" {
		albums = []string{f.AlbumID}
	}

	ver := f.Version
	if ver == "" && f.SHA256 != "" {
		ver = "sha256:" + strings.ToLower(f.SHA256)
	}
	resources := []model.Resource{{
		Role:      model.RoleOriginal,
		Name:      f.FileName,
		Size:      *f.Size,
		SHA256:    strings.ToLower(f.SHA256),
		Quality:   model.QualityOriginal,
		Version:   ver,
		SourceKey: c.key,
		Locator:   f.AlbumID + "|" + id,
	}}

	places := f.Places
	if len(places) == 0 {
		for _, seg := range []string{f.Country, f.Province, f.City} {
			if seg != "" {
				places = append(places, seg)
			}
		}
	}

	var lat, lon *float64
	if source.ValidGPS(f.Latitude, f.Longitude) {
		lat, lon = f.Latitude, f.Longitude
	}

	return model.Asset{
		ID:          id,
		Name:        f.FileName,
		Type:        typ,
		TakenLocal:  takenLocal,
		TakenOffset: takenOffset,
		Latitude:    lat,
		Longitude:   lon,
		Favorite:    f.Favorite,
		Edited:      f.Edited,
		Live:        f.Live,
		Screenshot:  f.Screenshot,
		HasRaw:      f.HasRaw,
		Title:       f.Title,
		Description: f.Description,
		Keywords:    f.Keywords,
		Persons:     f.Persons,
		Places:      places,
		Labels:      f.Labels,
		AlbumIDs:    albums,
		Resources:   resources,
		SourceKey:   c.key,
	}
}

func (c *CloudClient) ListResources(ctx context.Context, assetID string) ([]model.Resource, error) {
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	if c.listing == nil || c.listing.albums[assetID] == "" {
		return nil, source.ErrNotFound
	}
	refs := []galleryRef{{AlbumID: c.listing.albums[assetID], UniqueID: assetID}}
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	return c.galleryAsset(files[assetID]).Resources, nil
}
