package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
)

// ErrSessionExpired distinguishes a rejected credential from transport or
// protocol errors. Only this result may trigger interactive login.
var ErrSessionExpired = errors.New("cloud session expired")

const commonPath = "/html/getCommonParam"
const homePath = "/html/getHomeData"

// The web portal's home requests use operation 00001, client 02, epoch
// seconds, and eight non-zero decimal digits. The ID is not a credential.
func traceID(operation string) string {
	var digits [8]byte
	for i := range digits {
		digits[i] = '1' + byte(rand.Intn(9))
	}
	return fmt.Sprintf("%s_02_%d_%s", operation, time.Now().Unix(), digits[:])
}

type homeResult struct {
	Code        json.RawMessage `json:"code"`
	UserID      json.RawMessage `json:"userid"`
	AccountName string          `json:"accountName"`
	NickName    string          `json:"nickName"`
	IsLogin     json.RawMessage `json:"isLogin"`
}

func portalPost(ctx context.Context, client *http.Client, origin, path, csrf string) (homeResult, error) {
	var out homeResult
	trace := traceID("00001")
	body, _ := json.Marshal(map[string]string{"traceId": trace})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	h := req.Header
	portalHeaders(h, origin)
	if path == homePath {
		h.Set("x-hw-trace-id", trace)
	}
	if csrf != "" {
		h.Set("CSRFToken", csrf)
	}
	cp := *client
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cp.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, fmt.Errorf("cloud %s request failed", path)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return out, apperr.Wrap(apperr.Login, fmt.Errorf("%w: cloud %s returned HTTP 401", ErrSessionExpired, path))
	}
	if resp.StatusCode == 429 || resp.StatusCode >= 500 {
		return out, fmt.Errorf("cloud %s returned HTTP %d", path, resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return out, apperr.New(apperr.Login, "cloud %s returned HTTP %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return out, apperr.New(apperr.Login, "invalid cloud %s response", path)
	}
	switch trimJSON(out.Code) {
	case "401", "1001", "40100001":
		return out, apperr.Wrap(apperr.Login, ErrSessionExpired)
	}
	if trimJSON(out.Code) != "0" {
		return out, apperr.New(apperr.Login, "cloud %s did not return success", path)
	}
	// The portal's response interceptor copies the header into the shareToken
	// cookie. Its request interceptor reads the encoded cookie verbatim.
	if token := resp.Header.Get("CSRFToken"); token != "" {
		client.Jar.SetCookies(req.URL, []*http.Cookie{{Name: "shareToken", Value: encodeShareToken(token), Path: "/", Secure: req.URL.Scheme == "https"}})
	}
	return out, nil
}

// Match JavaScript encodeURIComponent, including literal plus and equals.
func encodeShareToken(s string) string {
	encoded := url.QueryEscape(s)
	return strings.NewReplacer("+", "%20", "%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*").Replace(encoded)
}

func initCloudHome(ctx context.Context, client *http.Client) error {
	var csrf string
	u, _ := url.Parse(auth.DefaultBaseURL + commonPath)
	for _, c := range client.Jar.Cookies(u) {
		if c.Name == "shareToken" {
			csrf = c.Value
			break
		}
	}
	_, err := portalPost(ctx, client, auth.DefaultBaseURL, commonPath, csrf)
	return err
}

// SessionCredentials includes cookies renewed by the verified portal response.
func (c *CloudClient) SessionCredentials() (string, string) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	return c.session.Cookie, c.session.CSRFToken
}

func (c *CloudClient) VerifySession(ctx context.Context) (*CloudUser, error) {
	user, err := c.verifySession(ctx, false)
	if errors.Is(err, ErrSessionExpired) && ctx.Err() == nil {
		return c.verifySession(ctx, true)
	}
	return user, err
}

func (c *CloudClient) verifySession(ctx context.Context, bootstrap bool) (*CloudUser, error) {
	c.sessionMu.Lock()
	sess := c.session
	c.sessionMu.Unlock()
	u, err := url.Parse(sess.BaseURL + c.endpoints.UserInfo)
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	req := http.Request{Header: http.Header{"Cookie": {sess.Cookie}}}
	cookies := req.Cookies()
	for _, cookie := range cookies {
		cookie.Path = "/"
	}
	jar.SetCookies(u, cookies)
	csrf := sess.CSRFToken
	if csrf == "" {
		csrf = auth.ExtractCSRF(sess.Cookie)
	}
	client := c.withJar(jar)
	// Repeat the portal bootstrap once using the original stored session.
	// Never forward cookies for a custom origin to the default portal.
	if bootstrap && sess.BaseURL == auth.DefaultBaseURL {
		if err := initCloudHome(ctx, client); err != nil {
			return nil, err
		}
		if refreshed := auth.ExtractCSRF(jarCookieHeader(jar, u.String())); refreshed != "" {
			csrf = refreshed
		}
	}
	resp, err := portalPost(ctx, client, sess.BaseURL, c.endpoints.UserInfo, csrf)
	if err != nil {
		return nil, err
	}
	login := trimJSON(resp.IsLogin)
	if login == "0" || strings.EqualFold(login, "false") {
		return nil, apperr.Wrap(apperr.Login, ErrSessionExpired)
	}
	var uid string
	if json.Unmarshal(resp.UserID, &uid) != nil {
		var num json.Number
		if json.Unmarshal(resp.UserID, &num) == nil {
			uid = num.String()
		}
	}
	if strings.TrimSpace(uid) == "" {
		return nil, apperr.New(apperr.Login, "cloud session did not return a user identity")
	}
	if sess.AccountID != "" && uid != sess.AccountID {
		return nil, apperr.New(apperr.Mismatch, "cloud session belongs to a different account")
	}
	label := resp.AccountName
	if label == "" {
		label = resp.NickName
	}
	if label == "" {
		label = uid
	}
	newCookie := jarCookieHeader(jar, u.String())
	newCSRF := csrf
	for _, cookie := range jar.Cookies(u) {
		if cookie.Name == "shareToken" {
			newCSRF = cookie.Value
			break
		}
	}
	c.sessionMu.Lock()
	c.session.Cookie = newCookie
	c.session.CSRFToken = newCSRF
	c.sessionMu.Unlock()
	return &CloudUser{UserID: uid, AccountLabel: auth.MaskAccount(label)}, nil
}

func portalHeaders(h http.Header, origin string) {
	h.Set("Content-Type", "application/json;charset=utf-8")
	h.Set("Accept", "application/json, text/plain, */*")
	h.Set("Origin", origin)
	h.Set("Referer", origin+"/home")
	h.Set("x-hw-device-category", "Web")
	h.Set("x-hw-device-type", "7")
	h.Set("x-hw-client-mode", "frontend")
	h.Set("x-hw-os-brand", "Web")
}
