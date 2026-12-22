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
	countPath   = "/portal/h5/album/v1/getAlbumCount"
	albumsPath  = "/portal/h5/album/v1/albumDirList"
	membersPath = "/portal/h5/album/v1/albumDirDetail"
	photosPath  = "/albumpc/v4/dayView"
)

type Client struct {
	s            session
	http         *http.Client
	mode, device json.RawMessage
	mu           sync.Mutex
	sign, bucket string
	expires      time.Time
}

// Match the shared transfer package's retry contract without leaking URLs.
type temporaryError struct{ error }

func (temporaryError) Temporary() bool { return true }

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

func (c *Client) request(ctx context.Context, method, path, ctype string, body io.Reader, byteRange string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.s.API+path, body)
	if err != nil {
		return nil, errors.New("invalid OPPO request")
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	req.Header.Set("User-Agent", c.s.Agent)
	req.Header.Set("Referer", c.s.Origin+"/module.html")
	req.Header.Set("Origin", c.s.Origin)
	req.Header.Set("Accept-Language", "zh-CN")
	if method == http.MethodPost {
		req.Header.Set("OCLOUD-AUTH-TERMINAL", "web")
		req.Header.Set("Content-Type", ctype)
		if ctype == "application/json" {
			req.Header.Set("OCLOUD-DIGITAL-ENVELOPE", "V2")
		}
	}
	for _, ck := range c.s.Cookies {
		if ck != nil && (ck.Path == "" || ck.Path == "/" || req.URL.Path == ck.Path || strings.HasPrefix(req.URL.Path, ck.Path+"/")) {
			req.AddCookie(ck)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, temporaryError{errors.New("OPPO network request failed")}
	}
	if resp.StatusCode != 200 && !(byteRange != "" && resp.StatusCode == 206) {
		resp.Body.Close()
		if method == http.MethodGet && (resp.StatusCode == 401 || resp.StatusCode == 403) {
			return nil, fmt.Errorf("%w (HTTP %d)", errMediaRejected, resp.StatusCode)
		}
		if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 302 {
			return nil, ErrLogin
		}
		err := fmt.Errorf("OPPO HTTP %d", resp.StatusCode)
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			return nil, temporaryError{err}
		}
		return nil, err
	}
	return resp, nil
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
	resp, err := c.request(ctx, "POST", path, "application/json", strings.NewReader(body), "")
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
	for _, p := range []string{"/albumpc/v1/sign", "/albumpc/v1/getRoute"} {
		form := url.Values{"ctoken": {c.s.CToken.String()}, "TOKENKEY": {c.s.Token}, "nonce": {strconv.Itoa(int(uuid.New().ID() % 100000000))}, "requestId": {uuid.NewString()}}
		resp, err := c.request(ctx, "POST", p, "application/x-www-form-urlencoded;charset=UTF-8", strings.NewReader(form.Encode()), "")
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
		if p == "/albumpc/v1/sign" {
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
