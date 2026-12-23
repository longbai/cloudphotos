package source

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

const galleryPageSize = 1000

type galleryStats struct {
	Photos  int         `json:"photoNum"`
	Videos  int         `json:"videoNum"`
	Version json.Number `json:"fversion"`
}

func (c *CloudClient) galleryStats(ctx context.Context) (galleryStats, error) {
	stats := galleryStats{Photos: -1, Videos: -1}
	err := c.postJSON(ctx, c.endpoints.Stats, map[string]any{"needRefresh": 0}, &stats)
	if err == nil && (stats.Photos < 0 || stats.Videos < 0) {
		err = fmt.Errorf("missing gallery counts")
	}
	return stats, err
}

type galleryListing struct {
	stats  galleryStats
	albums map[string]string // unique ID to album ID for this enumeration
}

type galleryRef struct {
	digest           string // Local version check only, never sent to the portal.
	AlbumID          string `json:"albumId"`
	UniqueID         string `json:"uniqueId"`
	FileName         string `json:"fileName,omitempty"`
	OwnerAndUniqueID string `json:"ownerAndUniqueId,omitempty"`
}

func (c *CloudClient) details(ctx context.Context, refs []galleryRef) (map[string]cloudFile, error) {
	var resp struct {
		Files []cloudFile `json:"fileList"`
	}
	if err := c.postJSON(ctx, c.endpoints.Details, map[string]any{"fileList": refs}, &resp); err != nil {
		return nil, err
	}
	files := make(map[string]cloudFile, len(refs))
	for _, f := range resp.Files {
		if f.UniqueID == "" || f.AlbumID == "" || f.FileName == "" || f.Size == nil || *f.Size < 0 {
			return nil, fmt.Errorf("incomplete gallery file metadata")
		}
		if f.SHA256 != "" {
			if b, err := hex.DecodeString(f.SHA256); err != nil || len(b) != 32 {
				return nil, fmt.Errorf("invalid gallery SHA-256")
			}
		}
		if _, exists := files[f.UniqueID]; exists {
			return nil, fmt.Errorf("duplicate gallery file metadata")
		}
		files[f.UniqueID] = f
	}
	if len(files) != len(refs) {
		return nil, fmt.Errorf("gallery returned %d details for %d files", len(files), len(refs))
	}
	for _, r := range refs {
		if files[r.UniqueID].AlbumID != r.AlbumID {
			return nil, fmt.Errorf("gallery file changed album during lookup")
		}
	}
	return files, nil
}

// ListAssets walks the separate photo and video lists. getSimpleFile returns
// hasMore=false even for intermediate pages; use the two server counts instead.
func (c *CloudClient) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	if cursor == "" {
		stats, err := c.galleryStats(ctx)
		if err != nil {
			return nil, "", err
		}
		c.listing = &galleryListing{stats: stats, albums: make(map[string]string)}
		cursor = "0"
	}
	offset, err := strconv.Atoi(cursor)
	l := c.listing
	if err != nil || l == nil || offset != len(l.albums) {
		return nil, "", fmt.Errorf("invalid gallery cursor")
	}
	total := l.stats.Photos + l.stats.Videos
	if total == 0 {
		return nil, "", nil
	}
	kind, start, end := 1, offset, l.stats.Photos
	if offset >= end {
		kind, start, end = 2, offset-l.stats.Photos, total
	}
	count := min(galleryPageSize, end-offset)
	if count <= 0 {
		return nil, "", fmt.Errorf("gallery cursor beyond end")
	}
	var resp struct {
		Files []galleryRef `json:"fileList"`
	}
	if err := c.postJSON(ctx, c.endpoints.PhotoList, map[string]any{"type": kind, "albumId": nil, "currentNum": start, "count": count}, &resp); err != nil {
		return nil, "", err
	}
	if len(resp.Files) == 0 || len(resp.Files) > count {
		return nil, "", fmt.Errorf("unexpected gallery page length at offset %d", offset)
	}
	page := make(map[string]string, len(resp.Files))
	for i, r := range resp.Files {
		if r.UniqueID == "" || r.AlbumID == "" || l.albums[r.UniqueID] != "" || page[r.UniqueID] != "" {
			return nil, "", fmt.Errorf("missing or repeated gallery ID at offset %d", offset+i)
		}
		page[r.UniqueID] = r.AlbumID
		resp.Files[i] = galleryRef{AlbumID: r.AlbumID, UniqueID: r.UniqueID}
	}
	files, err := c.details(ctx, resp.Files)
	if err != nil {
		return nil, "", err
	}
	for id, albumID := range page {
		l.albums[id] = albumID
	}
	out := make([]model.Asset, 0, len(resp.Files))
	for _, ref := range resp.Files {
		f := files[ref.UniqueID]
		if kind == 2 {
			f.MediaType = model.TypeVideo
		}
		out = append(out, c.galleryAsset(f))
	}
	if len(l.albums) < total {
		return out, strconv.Itoa(len(l.albums)), nil
	}
	after, err := c.galleryStats(ctx)
	if err != nil {
		return nil, "", err
	}
	if after != l.stats {
		return nil, "", fmt.Errorf("gallery changed during scan; retry to get a consistent snapshot")
	}
	return out, "", nil
}

// A fresh URL is tied to the web session. Keep the preparation, URL lookup
// and first GET together, then release the lock while the caller streams.
func (c *CloudClient) OpenStream(ctx context.Context, res model.Resource, offset int64) (io.ReadCloser, error) {
	return c.openRange(ctx, res, offset, 0)
}

func (c *CloudClient) openRange(ctx context.Context, res model.Resource, offset, length int64) (io.ReadCloser, error) {
	if res.SourceKey != c.key {
		return nil, fmt.Errorf("resource belongs to another cloud profile: %w", source.ErrNotFound)
	}
	if offset < 0 || res.Size >= 0 && offset > res.Size {
		return nil, fmt.Errorf("invalid gallery offset")
	}
	if offset > 0 && offset == res.Size {
		return http.NoBody, nil
	}
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	refs, err := c.originalRefs(ctx, []model.Resource{res})
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		urls, err := c.mediaURLs(ctx, refs, original, false)
		if err != nil {
			return nil, err
		}
		stream, err := c.downloadRange(ctx, urls[0], offset, length)
		if !errors.Is(err, errLinkRejected) {
			return stream, err
		}
		if attempt > 0 {
			// A rejected CDN link on one object does not prove the session expired.
			if _, verr := c.VerifySession(ctx); apperr.Code(verr) == apperr.Login {
				return nil, apperr.New(apperr.Login, "%v after refreshing link; verify the cloud session", err)
			}
			return nil, fmt.Errorf("%v after refreshing link", err)
		}
	}
}

var errLinkRejected = errors.New("download authorization rejected")

func (c *CloudClient) resourceRef(r model.Resource) (galleryRef, error) {
	album, id, ok := strings.Cut(r.Locator, "|")
	if !ok || album == "" || id == "" || r.SourceKey != c.key {
		return galleryRef{}, fmt.Errorf("invalid gallery resource: %w", source.ErrNotFound)
	}
	return galleryRef{AlbumID: album, UniqueID: id}, nil
}

func (f cloudFile) matches(r model.Resource) bool {
	return (r.Size < 0 || *f.Size == r.Size) && (r.SHA256 == "" || strings.EqualFold(r.SHA256, f.SHA256))
}

func (c *CloudClient) originalRefs(ctx context.Context, rs []model.Resource) ([]galleryRef, error) {
	refs := make([]galleryRef, len(rs))
	for i, r := range rs {
		ref, err := c.resourceRef(r)
		if err != nil {
			return nil, err
		}
		refs[i] = ref
	}
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	for i, ref := range refs {
		f := files[ref.UniqueID]
		if !f.matches(rs[i]) {
			return nil, fmt.Errorf("cloud file has changed; rescan the gallery")
		}
		refs[i].FileName, refs[i].OwnerAndUniqueID = f.FileName, f.OwnerAndUniqueID
		refs[i].digest = rs[i].SHA256
	}
	return refs, nil
}

type rendition string

const (
	original     rendition = "0"
	thumbnail    rendition = "1"
	largePreview rendition = "2"
)

// The portal can reorder links. Originals must be complete, while missing
// thumbnails are reported per item. Callers hold galleryMu through the GETs.
func (c *CloudClient) mediaURLs(ctx context.Context, refs []galleryRef, kind rendition, retry bool) ([]string, error) {
	if kind != thumbnail || retry {
		if err := c.postJSON(ctx, c.endpoints.PreProcess, map[string]any{"needToSignUrl": "", "httpMethod": "GET", "generateSignFlag": false}, nil); err != nil {
			return nil, err
		}
	}
	params := map[string]any{"fileList": refs, "type": kind}
	if kind == original {
		params["ownerId"] = nil
	} else {
		size := 350
		if kind == largePreview {
			size = 1920
		}
		params["thumbType"], params["thumbWidth"], params["thumbHeight"] = "imgszexqu", size, size
	}
	var reply struct {
		URLs []struct{ URL, UniqueID, SHA256 string } `json:"urlList"`
	}
	if err := c.postJSON(ctx, c.endpoints.DownloadURL, params, &reply); err != nil {
		return nil, err
	}
	pending := make(map[string]int, len(refs))
	for i, r := range refs {
		pending[r.UniqueID] = i
	}
	urls := make([]string, len(refs))
	for _, link := range reply.URLs {
		i, ok := pending[link.UniqueID]
		if !ok {
			return nil, fmt.Errorf("mismatched gallery download link")
		}
		delete(pending, link.UniqueID)
		if kind == original && (link.URL == "" || link.SHA256 != "" && refs[i].digest != "" && !strings.EqualFold(link.SHA256, refs[i].digest)) {
			return nil, fmt.Errorf("invalid or changed original download link")
		}
		urls[i] = link.URL
	}
	if kind == original && (len(pending) > 0 || len(reply.URLs) != len(refs)) {
		return nil, fmt.Errorf("missing original download link")
	}
	return urls, nil
}

func (c *CloudClient) download(ctx context.Context, raw string, offset int64) (io.ReadCloser, error) {
	return c.downloadRange(ctx, raw, offset, 0)
}

func (c *CloudClient) downloadRange(ctx context.Context, raw string, offset, length int64) (io.ReadCloser, error) {
	base, err := url.Parse(c.session.BaseURL)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid download URL")
	}
	sameOrigin := func(target *url.URL) bool {
		return target.Scheme == base.Scheme && (target.Host == base.Host || (securePortal(target) && securePortal(base) && target.Hostname() == base.Hostname()))
	}
	same := sameOrigin(u)
	client := *c.gallery
	// Streaming downloads must not be capped by the JSON API's total Client.Timeout;
	// Transport timeouts and ctx cancellation bound stalled transfers instead.
	client.Timeout = 0
	if !same {
		if u.Scheme != "https" {
			return nil, fmt.Errorf("invalid download origin")
		}
		client.Jar = nil
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		req.Header.Del("Referer")
		req.Header.Del("CSRFToken")
		if !sameOrigin(req.URL) {
			client.Jar = nil
			req.Header.Del("Cookie")
		}
		return nil
	}
	req := cloud.Request{Client: &client, Label: "cloud download", URL: raw, Header: make(http.Header), AllowPartial: true, Check: checkDownload}
	if same {
		req.Header.Set("Referer", c.session.BaseURL+"/home")
		if c.session.CSRFToken != "" {
			req.Header.Set("CSRFToken", c.session.CSRFToken)
		}
	}
	if length > 0 {
		req.Range = fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
	} else if offset > 0 {
		req.Range = fmt.Sprintf("bytes=%d-", offset)
	}
	resp, err := req.Do(ctx)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		if offset > 0 {
			if length > 0 {
				resp.Body.Close()
				return nil, fmt.Errorf("server ignored metadata range")
			}
			if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
				resp.Body.Close()
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, &cloud.TempError{Msg: "interrupted while skipping download prefix"}
			}
		}
	case http.StatusPartialContent:
		if !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", offset)) {
			resp.Body.Close()
			return nil, fmt.Errorf("wrong gallery download range")
		}
	}
	if length > 0 && strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected metadata response")
	}
	return cloud.RetryStream{ReadCloser: resp.Body, Msg: "interrupted gallery download"}, nil
}

func checkDownload(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w (HTTP %d)", errLinkRejected, resp.StatusCode)
	case http.StatusNotFound:
		return source.ErrNotFound
	}
	return nil
}

// Revision combines the server version and both media counts. A missing
// version cannot prove a gallery is unchanged, even with matching counts.
func (c *CloudClient) Revision(ctx context.Context) (string, error) {
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	s, err := c.galleryStats(ctx)
	return s.revision(), err
}

func (s galleryStats) revision() string {
	if s.Version == "" || s.Version == "0" {
		return ""
	}
	return fmt.Sprintf("%s/%d/%d", s.Version, s.Photos, s.Videos)
}

func (c *CloudClient) ListedRevision() string {
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	if c.listing == nil {
		return ""
	}
	return c.listing.stats.revision()
}
