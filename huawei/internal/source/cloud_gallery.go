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
	album, id, ok := strings.Cut(res.Locator, "|")
	if !ok || album == "" || id == "" {
		return nil, fmt.Errorf("missing cloud file locator; rescan the gallery")
	}
	c.galleryMu.Lock()
	defer c.galleryMu.Unlock()
	ref := galleryRef{AlbumID: album, UniqueID: id}
	files, err := c.details(ctx, []galleryRef{ref})
	if err != nil {
		return nil, err
	}
	f := files[id]
	if (res.Size >= 0 && *f.Size != res.Size) || (res.SHA256 != "" && !strings.EqualFold(res.SHA256, f.SHA256)) {
		return nil, fmt.Errorf("cloud file has changed; rescan the gallery")
	}
	ref.FileName = f.FileName
	ref.OwnerAndUniqueID = f.OwnerAndUniqueID
	for attempt := 0; ; attempt++ {
		raw, err := c.originalURL(ctx, ref, res.SHA256)
		if err != nil {
			return nil, err
		}
		stream, err := c.downloadRange(ctx, raw, offset, length)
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

func (c *CloudClient) originalURL(ctx context.Context, ref galleryRef, digest string) (string, error) {
	links, err := c.originalURLs(ctx, []galleryRef{ref})
	if err != nil {
		return "", err
	}
	return links[ref.UniqueID].validated(digest)
}

type originalLink struct {
	URL      string `json:"url"`
	UniqueID string `json:"uniqueId"`
	SHA256   string `json:"sha256"`
}

func (link originalLink) validated(digest string) (string, error) {
	if link.URL == "" {
		return "", fmt.Errorf("empty download link")
	}
	if link.SHA256 != "" && digest != "" && !strings.EqualFold(link.SHA256, digest) {
		return "", fmt.Errorf("download digest changed; rescan the gallery")
	}
	return link.URL, nil
}

func (c *CloudClient) prepareDownload(ctx context.Context) error {
	return c.postJSON(ctx, c.endpoints.PreProcess, map[string]any{"needToSignUrl": "", "httpMethod": "GET", "generateSignFlag": false}, nil)
}

func (c *CloudClient) originalURLs(ctx context.Context, refs []galleryRef) (map[string]originalLink, error) {
	if err := c.prepareDownload(ctx); err != nil {
		return nil, err
	}
	var reply struct {
		URLs []originalLink `json:"urlList"`
	}
	if err := c.postJSON(ctx, c.endpoints.DownloadURL, map[string]any{"fileList": refs, "type": "0", "ownerId": nil}, &reply); err != nil {
		return nil, err
	}
	links := make(map[string]originalLink, len(refs))
	for _, link := range reply.URLs {
		links[link.UniqueID] = link
	}
	if len(reply.URLs) != len(refs) || len(links) != len(refs) {
		return nil, fmt.Errorf("received %d links for %d requests", len(reply.URLs), len(refs))
	}
	for _, ref := range refs {
		if _, ok := links[ref.UniqueID]; !ok {
			return nil, fmt.Errorf("missing or mismatched original download link")
		}
	}
	return links, nil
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid cloud download request")
	}
	if same {
		req.Header.Set("Referer", c.session.BaseURL+"/home")
		if c.session.CSRFToken != "" {
			req.Header.Set("CSRFToken", c.session.CSRFToken)
		}
	}
	if length > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	} else if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &cloudTempErr{msg: "cloud download connection failed"}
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
				return nil, &cloudTempErr{msg: "interrupted while skipping download prefix"}
			}
		}
	case http.StatusPartialContent:
		if !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", offset)) {
			resp.Body.Close()
			return nil, fmt.Errorf("wrong gallery download range")
		}
	default:
		resp.Body.Close()
		switch {
		case resp.StatusCode == 429 || resp.StatusCode >= 500:
			return nil, &cloudTempErr{msg: fmt.Sprintf("download returned HTTP %d", resp.StatusCode), retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
		case resp.StatusCode == 401 || resp.StatusCode == 403:
			return nil, fmt.Errorf("%w (HTTP %d)", errLinkRejected, resp.StatusCode)
		case resp.StatusCode == 404:
			return nil, source.ErrNotFound
		default:
			return nil, fmt.Errorf("download returned HTTP %d", resp.StatusCode)
		}
	}
	if length > 0 && strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected metadata response")
	}
	return galleryStream{resp.Body}, nil
}

// Report interrupted response bodies to transfer.Fetch so its next attempt
// can request a fresh URL and resume at the number of bytes already written.
type galleryStream struct{ io.ReadCloser }

func (s galleryStream) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		return n, &cloudTempErr{msg: "interrupted gallery download"}
	}
	return n, err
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
