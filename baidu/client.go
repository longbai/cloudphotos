package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
)

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type Client struct {
	key              string
	http             *http.Client
	closeIdle        func()
	session          session
	albums           []camera
	resources        source.Originals
	albumIndex, page int
	pageStarts       map[string]bool
}

var _ source.IndexedClient = (*Client)(nil)

func newClient(s session, transport http.RoundTripper) *Client {
	tr, closeIdle := cloud.CloneTransport(transport, 45*time.Second)
	return &Client{session: s, closeIdle: closeIdle, http: &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		// Redirects to signed download URLs do not need the login cookies.
		r.Header.Del("Cookie")
		r.Header.Del("Referer")
		if len(via) > 6 || r.URL.Scheme != "https" || r.URL.User != nil || !strings.HasSuffix(r.URL.Hostname(), ".baidu.com") && !strings.HasSuffix(r.URL.Hostname(), ".baidupcs.com") {
			return errors.New("unexpected media redirect")
		}
		return nil
	}}}
}

func (c *Client) Key() string { return c.key }
func (c *Client) Close() error {
	if c.closeIdle != nil {
		c.closeIdle()
	}
	return nil
}
func (c *Client) Warnings() []string { return nil }
func (c *Client) Capabilities(context.Context) (model.Capabilities, error) {
	return model.Capabilities{Albums: true, CaptureTime: true, Range: true, Quality: true, Location: true, Places: true}, nil
}

func (c *Client) request(endpoint string, q url.Values, ua string) cloud.Request {
	req := cloud.Request{Client: c.http, Label: "Baidu Netdisk", URL: endpoint, Query: q, Check: checkResponse,
		Header: http.Header{"User-Agent": {ua}, "Referer": {home}, "Accept-Encoding": {"identity"}}}
	for name, value := range c.session.Cookies {
		req.Cookies = append(req.Cookies, &http.Cookie{Name: name, Value: value})
	}
	return req
}

func checkResponse(resp *http.Response) error {
	if resp.StatusCode == 401 || resp.Request.URL.Hostname() == "passport.baidu.com" {
		return loginRequired()
	}
	if resp.StatusCode != 200 && resp.StatusCode != 206 {
		var detail struct {
			Code    int    `json:"error_code"`
			Errno   int    `json:"errno"`
			Message string `json:"error_msg"`
		}
		// Report numeric service errors only. Responses may contain signed URLs.
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&detail)
		if detail.Errno == -9 {
			return errNotFound
		}
		if detail.Errno == -6 {
			return loginRequired()
		}
		if detail.Code == 0 {
			detail.Code = detail.Errno
		}
		if resp.StatusCode == http.StatusForbidden && detail.Code == 31326 {
			if _, raw, ok := strings.Cut(detail.Message, "hitcode:"); ok {
				if hit, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32); err == nil {
					return fmt.Errorf("Baidu Netdisk access denied (HTTP 403, code 31326, hitcode %d)", hit)
				}
			}
		}
		return cloud.StatusError(resp, fmt.Sprintf("Baidu Netdisk HTTP %d (code %d)", resp.StatusCode, detail.Code))
	}
	return nil
}

var errNotFound = errors.New("Baidu Netdisk directory not found")

func (c *Client) api(ctx context.Context, method string, q url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	q.Set("app_id", "250528")
	q.Set("web", "1")
	q.Set("clienttype", "0")
	resp, err := c.request(home+"api/"+method, q, userAgent).Do(ctx)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return errors.New("incomplete Baidu response")
	}
	var status struct {
		Code *int `json:"errno"`
	}
	if json.Unmarshal(data, &status) != nil || status.Code == nil {
		return errors.New("invalid Baidu response")
	}
	switch *status.Code {
	case 0:
	case -6, -4, 111:
		return loginRequired()
	case -9:
		return errNotFound
	default:
		return fmt.Errorf("Baidu Netdisk %s error %d", method, *status.Code)
	}
	if json.Unmarshal(data, out) != nil {
		return errors.New("invalid Baidu response fields")
	}
	return nil
}

type entry struct {
	ID       json.Number `json:"fs_id"`
	Path     string      `json:"path"`
	Dir      int         `json:"isdir"`
	Size     int64       `json:"size"`
	MD5      string      `json:"md5"`
	Modified int64       `json:"server_mtime"`
}

const pageSize = 1000

type camera struct {
	dir   string
	first []entry
}

func device(dir string) string {
	if path.Dir(dir) != "/" || path.Clean(dir) != dir {
		return ""
	}
	for _, prefix := range []string{"/来自:", "/来自："} {
		if s, ok := strings.CutPrefix(dir, prefix); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (c *Client) list(ctx context.Context, dir string, page int) ([]entry, error) {
	var result struct {
		List []entry `json:"list"`
	}
	err := c.api(ctx, "list", url.Values{"dir": {dir}, "page": {strconv.Itoa(page)}, "num": {strconv.Itoa(pageSize)}, "order": {"name"}, "desc": {"0"}}, &result)
	if err != nil {
		return nil, err
	}
	if result.List == nil || len(result.List) > pageSize {
		return nil, errors.New("invalid Baidu directory page")
	}
	for _, f := range result.List {
		if path.Dir(f.Path) != dir || path.Clean(f.Path) != f.Path || f.Path == dir {
			return nil, errors.New("unexpected Baidu directory entry")
		}
	}
	return result.List, nil
}

// Examine only the root and the exact camera suffix under matching devices.
func (c *Client) ListAlbums(ctx context.Context) ([]model.Album, error) {
	c.albums = nil
	c.resources = make(map[string]model.Resource)
	c.pageStarts = map[string]bool{}
	c.albumIndex, c.page = 0, 1
	var albums []model.Album
	seen := map[string]bool{}
	for page := 1; ; page++ {
		rows, err := c.list(ctx, "/", page)
		if err != nil {
			return nil, err
		}
		for _, f := range rows {
			if seen[f.Path] {
				return nil, errors.New("Baidu root pagination stalled")
			}
			seen[f.Path] = true
			name := device(f.Path)
			if f.Dir != 1 || name == "" {
				continue
			}
			dir := f.Path + "/DCIM/Camera"
			first, err := c.list(ctx, dir, 1)
			if errors.Is(err, errNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			c.albums = append(c.albums, camera{dir, first})
			albums = append(albums, model.Album{ID: dir, Name: name})
		}
		if len(rows) < pageSize {
			break
		}
	}
	if len(albums) == 0 {
		return nil, errors.New("no camera backup albums found under the Baidu Netdisk root (expected DCIM/Camera under a device backup folder)")
	}
	return albums, nil
}

func (c *Client) cursor() string {
	if c.albumIndex >= len(c.albums) || c.albumIndex == 0 && c.page == 1 {
		return ""
	}
	return fmt.Sprintf("%d/%d", c.albumIndex, c.page)
}

func (c *Client) ListAssets(ctx context.Context, cursor string) ([]model.Asset, string, error) {
	if cursor != c.cursor() || c.albumIndex >= len(c.albums) {
		return nil, "", errors.New("invalid Baidu page cursor")
	}
	album := &c.albums[c.albumIndex]
	rows := album.first
	album.first = nil
	if c.page > 1 {
		var err error
		rows, err = c.list(ctx, album.dir, c.page)
		if err != nil {
			return nil, "", err
		}
	}
	if len(rows) > 0 {
		if c.pageStarts[rows[0].Path] {
			return nil, "", errors.New("Baidu camera pagination stalled")
		}
		c.pageStarts[rows[0].Path] = true
	}
	var assets []model.Asset
	for _, f := range rows {
		name := path.Base(f.Path)
		kind := source.MediaType(name)
		if f.Dir != 0 || kind == "" {
			continue
		}
		id := f.ID.String()
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil || n == 0 || f.Size < 0 || !source.ValidRel(name) {
			return nil, "", errors.New("invalid Baidu media entry")
		}
		if _, ok := c.resources[id]; ok {
			return nil, "", errors.New("duplicate Baidu asset during pagination")
		}
		version := f.MD5
		if version == "" && f.Modified > 0 {
			version = fmt.Sprintf("%d-%d", f.Modified, f.Size)
		}
		r := model.Resource{SourceKey: c.key, Name: name, Size: f.Size, Version: version, Locator: f.Path, Role: model.RoleOriginal, Quality: model.QualityOriginal}
		c.resources[id] = r
		a := model.Asset{ID: id, SourceKey: c.key, Name: name, Type: kind, AlbumIDs: []string{album.dir}, Resources: []model.Resource{r}}
		assets = append(assets, a)
	}
	if len(rows) == pageSize {
		c.page++
	} else {
		c.albumIndex++
		c.page = 1
	}
	return assets, c.cursor(), nil
}

func (c *Client) ListResources(ctx context.Context, id string) ([]model.Resource, error) {
	return c.resources.ListResources(ctx, id)
}
