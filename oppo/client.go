package oppo

import (
	"bytes"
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
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/longbai/cloudphotos/internal/cloud"
)

const (
	signPath      = "/albumpc/v1/sign"
	routePath     = "/albumpc/v1/getRoute"
	thumbnailPath = "/albumpc/v2/getThumbnail"
	downloadPath  = "/albumpc/v4/download_file"
	countPath     = "/portal/h5/album/v1/getAlbumCount"
	albumsPath    = "/portal/h5/album/v1/albumDirList"
	membersPath   = "/portal/h5/album/v1/albumDirDetail"
	photosPath    = "/albumpc/v4/dayView"
)

type Client struct {
	s            session
	http         *http.Client
	mode, device json.RawMessage
	mu           sync.Mutex
	sign, bucket string
	expires      time.Time
}

var errMediaRejected = errors.New("OPPO media request rejected")

func newClient(s session) *Client {
	var id []json.RawMessage
	if err := json.Unmarshal([]byte(s.Identity), &id); err != nil || len(id) != 3 {
		id = make([]json.RawMessage, 3)
	}
	transport, _ := cloud.CloneTransport(http.DefaultTransport, 45*time.Second)
	return &Client{s: s, mode: id[1], device: id[2], http: &http.Client{Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 8 || r.URL.Scheme != "https" || r.URL.User != nil || via[0].Method != http.MethodGet {
			return http.ErrUseLastResponse
		}
		// CDN URLs carry their own authorization. Never forward login credentials.
		r.Header.Del("Cookie")
		r.Header.Del("Referer")
		r.Header.Del("Origin")
		return nil
	}}}
}

var _ webClient = (*Client)(nil)

func (c *Client) Key() string  { return c.s.key() }
func (c *Client) Close() error { c.http.CloseIdleConnections(); return nil }

// Open validates a stored session without ever launching a browser.
func Open(ctx context.Context, dir string) (*Client, error) {
	s, err := load(dir)
	if err != nil {
		return nil, err
	}
	return verify(ctx, s)
}

func verify(ctx context.Context, s session) (*Client, error) {
	c := newClient(s)
	if _, err := c.post(ctx, countPath, map[string]any{}); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) request(ctx context.Context, path string, req cloud.Request) (*http.Response, error) {
	req.Client, req.URL, req.Label, req.Cookies = c.http, c.s.API+path, "OPPO", c.s.Cookies
	req.Header = http.Header{"User-Agent": {c.s.Agent}, "Referer": {c.s.Origin + "/module.html"}, "Origin": {c.s.Origin}, "Accept-Language": {"zh-CN"}}
	post := req.Body != nil || req.Form != nil
	if post {
		req.Method = http.MethodPost
		req.Header.Set("OCLOUD-AUTH-TERMINAL", "web")
		if req.Form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
		} else {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("OCLOUD-DIGITAL-ENVELOPE", "V2")
		}
	}
	req.Check = func(resp *http.Response) error {
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			if !post {
				return fmt.Errorf("%w (HTTP %d)", errMediaRejected, resp.StatusCode)
			}
			return ErrLogin
		case http.StatusFound:
			return ErrLogin
		}
		return nil
	}
	return req.Do(ctx)
}

func (c *Client) post(ctx context.Context, path string, fields map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	payload := make(map[string]any, len(fields)+6)
	for k, v := range fields {
		payload[k] = v
	}
	payload["businessType"], payload["deviceId"] = c.mode, c.device
	payload["TOKENKEY"], payload["ctoken"] = c.s.Token, c.s.CToken
	payload["nonce"], payload["requestId"] = uuid.New().ID()%100000000, uuid.NewString()
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	e, body, err := seal(data)
	if err != nil {
		return nil, err
	}
	resp, err := c.request(ctx, path, cloud.Request{Body: strings.NewReader(body)})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimSpace(raw)
	if !bytes.HasPrefix(raw, []byte("{")) {
		enc, err := base64.StdEncoding.DecodeString(strings.Trim(string(raw), "\""))
		if err != nil {
			return nil, errors.New("invalid OPPO response format")
		}
		raw = e.apply(enc)
	}
	var res struct {
		Code int
		Data json.RawMessage
	}
	if json.Unmarshal(raw, &res) != nil {
		return nil, errors.New("invalid OPPO response")
	}
	if res.Code == 401 || res.Code == 403 {
		return nil, ErrLogin
	}
	if res.Code != 200 || len(res.Data) == 0 || string(res.Data) == "null" {
		return nil, fmt.Errorf("OPPO %s response code %d", path, res.Code)
	}
	return res.Data, nil
}

func (c *Client) invalidateMediaAuth() {
	c.mu.Lock()
	c.expires = time.Time{}
	c.mu.Unlock()
}

// mediaAuth uses the website's normal short-lived media ticket.
func (c *Client) mediaAuth(ctx context.Context) (string, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.sign, c.bucket, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for _, p := range []string{signPath, routePath} {
		form := url.Values{"ctoken": {c.s.CToken.String()}, "TOKENKEY": {c.s.Token}, "nonce": {strconv.Itoa(int(uuid.New().ID() % 100000000))}, "requestId": {uuid.NewString()}}
		resp, err := c.request(ctx, p, cloud.Request{Form: form})
		if err != nil {
			return "", "", err
		}
		var result struct {
			ErrorCode int
			Token     string
			Route     struct{ Bucket string }
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result)
		resp.Body.Close()
		if err != nil || result.ErrorCode != 0 {
			return "", "", fmt.Errorf("OPPO media authorization failed (%d)", result.ErrorCode)
		}
		if p == signPath {
			c.sign = result.Token
		} else {
			c.bucket = result.Route.Bucket
		}
	}
	if c.sign == "" || c.bucket == "" {
		return "", "", errors.New("OPPO media ticket incomplete")
	}
	c.expires = time.Now().Add(10 * time.Minute)
	return c.sign, c.bucket, nil
}
