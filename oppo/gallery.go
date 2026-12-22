package oppo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/cloud"
)

type Ref struct {
	ID    string `json:"id"`
	File  string `json:"file"`
	Name  string `json:"name"`
	Media int    `json:"media"`
}
type Item struct {
	Ref
	Size, Taken *int64
	Date        string
	Lat, Lon    json.Number
}
type Album struct{ ID, Name string }
type Page struct {
	Albums []Album
	Items  []Item
	More   *bool
	Next   string
}

// Some identifiers are JSON numbers, others are strings. Preserve all digits.
type scalar string

func (s *scalar) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, (*string)(s))
	}
	if string(b) == "null" {
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*s = scalar(n)
	return nil
}

type mediaItem struct {
	GlobalUniqID, OosID, FileName      scalar
	FileMediaType, FileSize, Datetaken scalar
	Latitude, Longitude                scalar
}

func integer(s scalar) *int64 {
	v, err := strconv.ParseInt(string(s), 10, 64)
	if err != nil {
		return nil
	}
	return &v
}
func (c *Client) List(ctx context.Context, kind, cursor, album string) (Page, error) {
	var page Page
	var path string
	args := map[string]any{}
	switch kind {
	case "albums":
		if cursor == "" {
			cursor = "0"
		}
		path = albumsPath
		args["last"], args["type"] = cursor, 1
	case "members":
		path = membersPath
		args["transparent"], args["albumId"], args["expectMinSize"], args["mediaTypeDesc"] = cursor, album, 200, "all"
	case "photos":
		path = photosPath
		args["transparent"], args["firstPage"] = cursor, cursor == ""
	default:
		return page, errors.New("unsupported OPPO listing")
	}
	data, err := c.post(ctx, path, args)
	if err != nil {
		return page, err
	}
	var result struct {
		HasMore, Final    *bool
		Last, Transparent scalar
		AlbumContents     []struct{ AlbumID, AlbumName, AlbumType scalar }
		Items             []struct {
			Date                                string
			CloudAlbumItemList, AlbumH5ItemList []mediaItem
		}
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return page, fmt.Errorf("invalid OPPO %s page: %w", kind, err)
	}
	page.More = result.HasMore
	if kind == "albums" {
		page.Next = string(result.Last)
		if result.AlbumContents == nil {
			return page, errors.New("missing OPPO album list")
		}
		page.Albums = []Album{}
		for _, a := range result.AlbumContents {
			if a.AlbumType == "1" {
				page.Albums = append(page.Albums, Album{string(a.AlbumID), string(a.AlbumName)})
			}
		}
		return page, nil
	}
	if result.Items == nil {
		return page, errors.New("missing OPPO media list")
	}
	page.Next = string(result.Transparent)
	if kind == "photos" && result.Final != nil {
		more := !*result.Final
		page.More = &more
	}
	page.Items = []Item{}
	for _, group := range result.Items {
		items := group.CloudAlbumItemList
		if kind == "members" {
			items = group.AlbumH5ItemList
		}
		if items == nil {
			return page, errors.New("missing OPPO date group")
		}
		for _, m := range items {
			media, _ := strconv.Atoi(string(m.FileMediaType))
			page.Items = append(page.Items, Item{Ref: Ref{string(m.GlobalUniqID), string(m.OosID), string(m.FileName), media}, Size: integer(m.FileSize), Taken: integer(m.Datetaken), Date: group.Date, Lat: json.Number(m.Latitude), Lon: json.Number(m.Longitude)})
		}
	}
	return page, nil
}

func (c *Client) media(ctx context.Context, r Ref, width int, byteRange string) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		sign, bucket, err := c.mediaAuth(ctx)
		if err != nil {
			return nil, err
		}
		params := url.Values{"sign": {sign}, "bucket": {bucket}, "fileId": {r.File}, "fileName": {base64.RawURLEncoding.EncodeToString([]byte(r.Name))}}
		path := "/albumpc/v2/getThumbnail"
		if width == 0 {
			path = "/albumpc/v4/download_file"
			params.Set("globalUniqId", r.ID)
			params.Set("businessType", strings.Trim(string(c.mode), "\""))
			params.Set("deviceId", strings.Trim(string(c.device), "\""))
			params.Set("ts", strconv.FormatInt(time.Now().UnixMilli(), 10))
		} else {
			params.Set("fileType", strconv.Itoa(r.Media))
			params.Set("globalId", r.ID)
			params.Set("ctoken", c.s.CToken.String())
			params.Set("w", strconv.Itoa(width))
			params.Set("h", strconv.Itoa(width))
			params.Set("r", "0")
		}
		resp, err := c.request(ctx, "GET", path+"?"+params.Encode(), "", nil, byteRange)
		if errors.Is(err, errMediaRejected) {
			if attempt == 0 {
				c.invalidateMediaAuth()
				continue
			}
			if _, verr := c.post(ctx, countPath, map[string]any{}); errors.Is(verr, ErrLogin) {
				return nil, ErrLogin
			}
			return nil, err
		}
		if err != nil {
			return nil, err
		}
		mime := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.HasPrefix(mime, "text/") || strings.Contains(mime, "json") || strings.Contains(mime, "xml") {
			resp.Body.Close()
			return nil, errors.New("OPPO did not return media")
		}
		return resp, nil
	}
}
func (c *Client) Preview(ctx context.Context, r Ref, large bool) ([]byte, error) {
	width := 250
	if large {
		width = 1920
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := c.media(ctx, r, width, "")
	if err != nil {
		return nil, err
	}
	body := resp.Body
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, (16<<20)+1))
	if len(data) > 16<<20 {
		return nil, errors.New("OPPO preview too large")
	}
	return data, err
}
func (c *Client) Download(ctx context.Context, r Ref) (io.ReadCloser, error) {
	resp, err := c.media(ctx, r, 0, "")
	if err != nil {
		return nil, err
	}
	return cloud.RetryStream{ReadCloser: resp.Body, Msg: "interrupted OPPO download"}, nil
}

// ReadRange accepts a full response for a prefix, closing it after the
// requested bytes. Never drain an entire movie to reach its trailer.
func (c *Client) ReadRange(ctx context.Context, r Ref, start, n int64) ([]byte, int64, error) {
	if start < 0 || n <= 0 || n > 128<<10 || start+n <= start {
		return nil, 0, errors.New("invalid OPPO metadata range")
	}
	resp, err := c.media(ctx, r, 0, fmt.Sprintf("bytes=%d-%d", start, start+n-1))
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	size := resp.ContentLength
	if resp.StatusCode == http.StatusPartialContent {
		var lo, hi int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &lo, &hi, &size); err != nil || lo != start || size <= start || hi != min(start+n, size)-1 {
			return nil, 0, errors.New("invalid OPPO Content-Range")
		}
	} else if start != 0 {
		return nil, 0, errors.New("OPPO server ignored metadata range")
	}
	if size >= 0 {
		n = min(n, size-start)
	}
	probe := n
	if size < 0 {
		probe = n + 1
	}
	b := make([]byte, probe)
	got, err := io.ReadFull(resp.Body, b)
	if size < 0 {
		if err == io.ErrUnexpectedEOF || err == io.EOF {
			return b[:got], int64(got), nil
		}
		if err == nil {
			// More bytes exist beyond n; do not fabricate a total file size.
			return b[:n], -1, nil
		}
	}
	return b[:got], size, err
}
