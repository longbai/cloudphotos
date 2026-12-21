package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/auth"
)

// DefaultIDBaseURL is the Huawei ID CAS portal used by cloud.huawei.com QR login.
const DefaultIDBaseURL = "https://id5.cloud.huawei.com"

const (
	huaweiClientID     = "4805300"
	huaweiLoginChannel = "1000002"
	huaweiClientType   = "1"
	huaweiQRVersion    = "40200"
	huaweiCVersion     = "UP_CAS_6.26.4.100_blue"
)

// ErrQRExpired is returned when a QR login challenge expires so callers can auto-refresh.
var ErrQRExpired = errors.New("QR code expired")

// QRSession holds an in-flight Huawei ID QR login challenge.
type QRSession struct {
	page         qrPage
	IDBaseURL    string
	QRCode       string
	QRToken      string
	QRContent    string
	PollInterval time.Duration
	ExpiresAt    time.Time
	jar          http.CookieJar
	referer      string
}

// QRStatus represents one poll step during QR login.
type QRStatus string

const (
	QRPending   QRStatus = "pending"
	QRScanned   QRStatus = "scanned"
	QRConfirmed QRStatus = "confirmed"
	QRExpired   QRStatus = "expired"
	QRCanceled  QRStatus = "canceled"
)

func (c *CloudClient) idBaseURL() string {
	if c.endpoints.IDBaseURL != "" {
		return strings.TrimRight(c.endpoints.IDBaseURL, "/")
	}
	// When BaseURL is overridden in tests (not cloud.huawei.com), reuse BaseURL.
	if c.session.BaseURL != "" && c.session.BaseURL != auth.DefaultBaseURL {
		return strings.TrimRight(c.session.BaseURL, "/")
	}
	return DefaultIDBaseURL
}

// Huawei selects a regional CAS host on the portal landing page.
var loginFrame = regexp.MustCompile(`https://id[0-9]+\.cloud\.huawei\.com/CAS/portal/cloudIframeLogin\.html[^"'< >]*`)

func (c *CloudClient) qrPortal(ctx context.Context, client *http.Client) (string, string, error) {
	base := c.idBaseURL()
	fallback := base + "/CAS/portal/cloudIframeLogin.html"
	if c.session.BaseURL != auth.DefaultBaseURL || c.endpoints.IDBaseURL != "" {
		return base, fallback, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.session.BaseURL+"/", nil)
	if err != nil {
		return "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("open Huawei Cloud login page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Huawei Cloud login page returned HTTP %d", resp.StatusCode)
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", "", err
	}
	frame := html.UnescapeString(string(loginFrame.Find(page)))
	if frame == "" {
		return base, fallback, nil
	}
	u, err := url.Parse(frame)
	if err != nil {
		return "", "", errors.New("invalid Huawei login frame")
	}
	return "https://" + u.Host, frame, nil
}

// The CAS session and page tokens must survive until codeRemoteLogin.
type qrPage struct {
	Success json.RawMessage `json:"isSuccess"`
	Token   string          `json:"pageToken"`
	Key     string          `json:"pageTokenKey"`
	Local   struct {
		Content string `json:"getqrContent"`
		Version string `json:"cookieVersion"`
	} `json:"localInfo"`
}

func initQRPage(ctx context.Context, client *http.Client, base, referer string) (qrPage, error) {
	var page qrPage
	frame, err := url.Parse(referer)
	if err != nil {
		return page, err
	}
	form := frame.Query()
	form.Set("pageName", "login")
	form.Set("interfaceName", "login/getPageInfo")
	form.Set("urlParam", frame.RawQuery)
	form.Set("languageCode", form.Get("lang"))
	form.Set("regionCode", form.Get("countryCode"))
	form.Del("countryCode")
	endpoint := base + "/CAS/IDM_W/ajaxHandler/login/getPageInfo?cVersion=" + strings.TrimSuffix(huaweiCVersion, "_blue")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return page, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", base)
	req.Header.Set("Referer", referer)
	resp, err := client.Do(req)
	if err != nil {
		return page, fmt.Errorf("initialize Huawei ID: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return page, fmt.Errorf("Huawei ID initialization returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&page); err != nil {
		return page, fmt.Errorf("decode Huawei ID page: %w", err)
	}
	if trimJSON(page.Success) != "1" || page.Token == "" || page.Key == "" {
		return page, apperr.New(apperr.Login, "Huawei ID login page did not provide session tokens")
	}
	return page, nil
}

// StartQRLogin calls Huawei ID's /DimensionalCode/getqrInfo directly via HTTP
// (no browser required) and returns a QRSession ready to render in the terminal.
func (c *CloudClient) StartQRLogin(ctx context.Context) (*QRSession, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	httpClient := c.withJar(jar)
	idBase, referer, err := c.qrPortal(ctx, httpClient)
	if err != nil {
		return nil, err
	}

	ep := c.endpoints.QRStart
	if ep == "" {
		ep = DefaultCloudEndpoints().QRStart
	}
	var page qrPage
	form := url.Values{"appID": {"com.huawei.hwidweb"}, "confirmFlag": {"1"}, "version": {huaweiQRVersion}, "reqClientType": {"700"}, "loginChannel": {"7000700"}, "appBrand": {"HUAWEI"}}
	if c.session.BaseURL == auth.DefaultBaseURL && c.endpoints.IDBaseURL == "" {
		page, err = initQRPage(ctx, httpClient, idBase, referer)
		if err != nil {
			return nil, err
		}
		content, err := url.Parse(page.Local.Content)
		if err != nil || content.Query().Get("appID") == "" {
			return nil, errors.New("invalid Huawei QR configuration")
		}
		for key := range form {
			if v := content.Query().Get(key); v != "" {
				form.Set(key, v)
			}
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, idBase+ep, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", idBase)
	req.Header.Set("Referer", referer)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request QR code failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("QR login init (%s) returned HTTP %d", ep, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var res struct {
		ResultCode   json.RawMessage `json:"resultCode"`
		ErrorDesc    string          `json:"errorDesc"`
		Content      string          `json:"content"`
		QRCode       string          `json:"qrCode"`
		QRToken      string          `json:"qrToken"`
		CreatedTime  json.Number     `json:"qrCodeCreateTime"`
		ExpiredTime  json.Number     `json:"expiredTime"` // epoch ms
		PollInterval int             `json:"pollInterval"`
		ExpiresIn    int             `json:"expiresIn"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode QR login init response: %w", err)
	}
	if rc := strings.Trim(string(res.ResultCode), `" `); rc != "" && rc != "0" {
		return nil, fmt.Errorf("QR login init error %s: %s", rc, res.ErrorDesc)
	}
	if res.Content == "" {
		return nil, fmt.Errorf("QR login init response did not include content")
	}
	qrCode := res.QRCode
	if qrCode == "" {
		if u, err := url.Parse(res.Content); err == nil {
			qrCode = u.Query().Get("qRCode")
		}
	}
	interval := time.Duration(res.PollInterval) * time.Second
	if interval <= 0 {
		interval = 2 * time.Second
	}
	expiresAt := time.Now().Add(3 * time.Minute)
	if ms, err := res.ExpiredTime.Int64(); err == nil && ms > 0 {
		// Refresh slightly before server expiry so user never scans a stale code.
		expiresAt = time.UnixMilli(ms).Add(-5 * time.Second)
		// Use the server's clock for both timestamps when possible.
		if created, err := res.CreatedTime.Int64(); err == nil && created > 0 {
			expiresAt = time.Now().Add(expiresAt.Sub(time.UnixMilli(created)))
		}
	} else if res.ExpiresIn > 0 {
		expiresAt = time.Now().Add(time.Duration(res.ExpiresIn) * time.Second)
	}
	if !expiresAt.After(time.Now()) {
		return nil, apperr.New(apperr.Login, "Huawei returned an expired QR code")
	}
	return &QRSession{
		page:         page,
		IDBaseURL:    idBase,
		referer:      referer,
		QRCode:       qrCode,
		QRToken:      res.QRToken,
		QRContent:    res.Content,
		PollInterval: interval,
		ExpiresAt:    expiresAt,
		jar:          jar,
	}, nil
}

// WaitQRLogin polls /DimensionalCode/async until the user confirms on their phone,
// then exchanges the confirmation code via /CAS/IDM_W/ajaxHandler/codeRemoteLogin
// and follows callbackURL to collect cloud.huawei.com session cookies.
func (c *CloudClient) WaitQRLogin(ctx context.Context, qs *QRSession, onStatus func(QRStatus)) (cookieHeader, csrfToken string, err error) {
	httpClient := c.withJar(qs.jar)
	ep := c.endpoints.QRPoll
	if ep == "" {
		ep = DefaultCloudEndpoints().QRPoll
	}
	last := QRStatus("")

	for {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		if time.Now().After(qs.ExpiresAt) {
			return "", "", apperr.Wrap(apperr.Login, ErrQRExpired)
		}

		pollURL := fmt.Sprintf("%s%s?version=%s&t=%f", qs.IDBaseURL, ep, huaweiQRVersion, rand.Float64())
		form := url.Values{}
		if qs.QRToken != "" {
			form.Set("qrToken", qs.QRToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, pollURL, strings.NewReader(form.Encode()))
		if err != nil {
			return "", "", err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Origin", qs.IDBaseURL)
		req.Header.Set("Referer", qs.referer)

		resp, err := httpClient.Do(req)
		if err != nil {
			return "", "", fmt.Errorf("poll QR status failed: %w", err)
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if rerr != nil {
			return "", "", rerr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", "", fmt.Errorf("QR poll (%s) returned HTTP %d", ep, resp.StatusCode)
		}

		var poll struct {
			ResultCode  json.RawMessage `json:"resultCode"`
			UserID      json.RawMessage `json:"userID"`
			SiteID      json.RawMessage `json:"siteID"`
			AccountType json.RawMessage `json:"accountType"`
			Code        string          `json:"code"`
			UserAccount string          `json:"userAccount"`
			OpType      json.RawMessage `json:"opType"`
			CallbackURL string          `json:"callbackURL"`
			CSRFToken   string          `json:"csrfToken"`
		}
		if err := json.Unmarshal(raw, &poll); err != nil {
			return "", "", fmt.Errorf("decode QR poll response: %w", err)
		}
		rc := strings.Trim(string(poll.ResultCode), `" `)
		var st QRStatus
		switch rc {
		case "0":
			st = QRConfirmed
		case "103000201":
			st = QRExpired
		case "103000202":
			st = QRScanned
		case "103000200":
			st = QRPending
		default:
			if _, err := strconv.Atoi(rc); err != nil {
				return "", "", apperr.New(apperr.Login, "invalid QR poll result")
			}
			return "", "", apperr.New(apperr.Login, "QR login failed (code %s)", rc)
		}
		if st == QRPending && last == QRScanned {
			st = QRScanned
		}
		if st != last && onStatus != nil {
			onStatus(st)
			last = st
		}

		switch st {
		case QRConfirmed:
			cbURL := poll.CallbackURL
			if cbURL == "" && poll.Code != "" {
				cbURL, err = c.exchangeQRCode(ctx, httpClient, qs, trimJSON(poll.UserID), trimJSON(poll.SiteID), trimJSON(poll.AccountType), poll.Code, poll.UserAccount, trimJSON(poll.OpType))
				if err != nil {
					return "", "", err
				}
			}
			if cbURL == "" {
				return "", "", apperr.New(apperr.Login, "missing Huawei login callback")
			}
			if err := c.followQRCallback(ctx, httpClient, cbURL); err != nil {
				return "", "", err
			}
			ck := jarCookieHeader(qs.jar, c.session.BaseURL+c.endpoints.UserInfo)
			if ck == "" {
				return "", "", apperr.New(apperr.Login, "QR login confirmed but no session cookies were received")
			}
			csrf := auth.ExtractCSRF(ck)
			if csrf == "" {
				csrf = strings.TrimSpace(poll.CSRFToken)
			}
			return ck, csrf, nil
		case QRExpired:
			return "", "", apperr.Wrap(apperr.Login, ErrQRExpired)
		}

		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(min(qs.PollInterval, time.Until(qs.ExpiresAt))):
		}
	}
}

func (c *CloudClient) followQRCallback(ctx context.Context, client *http.Client, raw string) error {
	base, err := url.Parse(c.session.BaseURL)
	if err != nil {
		return err
	}
	u, err := base.Parse(raw)
	if err != nil {
		return apperr.New(apperr.Login, "invalid login callback")
	}
	allowed := func(v *url.URL) bool {
		host := strings.TrimSuffix(v.Host, ":443")
		return v.User == nil && v.Scheme == base.Scheme && (v.Host == base.Host || (base.Scheme == "https" && host == strings.TrimSuffix(base.Host, ":443")))
	}
	if !allowed(u) {
		return apperr.New(apperr.Login, "unexpected login callback origin")
	}
	cp := *client
	var blocked string
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// CAS can route a verified user to a regional Huawei Cloud host.
		// Leave cookie selection to the jar and never forward ticket-bearing URLs.
		req.Header.Del("Referer")
		host := req.URL.Hostname()
		regional := c.session.BaseURL == auth.DefaultBaseURL && req.URL.Scheme == "https" && req.URL.User == nil &&
			(req.URL.Port() == "" || req.URL.Port() == "443") && strings.HasSuffix(host, ".cloud.huawei.com")
		if len(via) >= 10 {
			blocked = "too many redirects at " + host
			return http.ErrUseLastResponse
		}
		if !allowed(req.URL) && !regional {
			blocked = "unexpected redirect to " + req.URL.Scheme + "://" + host
			return http.ErrUseLastResponse
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return apperr.New(apperr.Login, "invalid login callback")
	}
	resp, err := cp.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A transport error can contain a one-time ticket in its URL.
		return apperr.New(apperr.Login, "Huawei login callback failed")
	}
	defer resp.Body.Close()
	if blocked != "" {
		return apperr.New(apperr.Login, "Huawei login callback returned HTTP %d (%s)", resp.StatusCode, blocked)
	}
	if resp.Request != nil && c.session.BaseURL == auth.DefaultBaseURL && resp.Request.URL.Path == "/oauth2/v3/authorize" && resp.StatusCode == 200 {
		return completeOAuth(ctx, &cp, resp.Request.URL)
	}
	if resp.Request != nil && strings.EqualFold(resp.Request.URL.Path, "/twoStepVerify") {
		return apperr.New(apperr.Login, "Huawei Cloud requires two-step verification; complete it at cloud.huawei.com and use auth login --stdin")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apperr.New(apperr.Login, "Huawei login callback returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *CloudClient) exchangeQRCode(ctx context.Context, httpClient *http.Client, qs *QRSession, userID, siteID, accountType, code, userAccount, opType string) (string, error) {
	ep := c.endpoints.QRExchange
	if ep == "" {
		ep = DefaultCloudEndpoints().QRExchange
	}
	loginAction := c.session.BaseURL + "/others/login.action"
	lang := "zh-cn"
	if frame, err := url.Parse(qs.referer); err == nil {
		if l := frame.Query().Get("lang"); l != "" {
			lang = l
		}
		if frame.Query().Get("service") == auth.DefaultBaseURL+":443/others/login.action" && c.session.BaseURL == auth.DefaultBaseURL {
			loginAction = frame.Query().Get("service")
		}
	}
	form := url.Values{
		"loginUrl":      {loginAction},
		"service":       {loginAction},
		"reqClientType": {huaweiClientType},
		"loginChannel":  {huaweiLoginChannel},
		"lang":          {lang},
		"appID":         {"com.huawei.hwidweb"},
		"clientID":      {huaweiClientID},
		"languageCode":  {lang},
		"userID":        {userID},
		"siteID":        {siteID},
		"accountType":   {accountType},
		"code":          {code},
		"qrCode":        {qs.QRCode},
		"userAccount":   {userAccount},
		"opType":        {opType},
	}
	version := huaweiCVersion
	if qs.page.Token != "" {
		form.Set("pageToken", qs.page.Token)
		form.Set("pageTokenKey", qs.page.Key)
		if qs.page.Local.Version != "" {
			version = qs.page.Local.Version
		}
	}
	u := fmt.Sprintf("%s%s?cVersion=%s&reflushCode=%f", qs.IDBaseURL, ep, url.QueryEscape(version), rand.Float64())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", qs.IDBaseURL)
	req.Header.Set("Referer", qs.referer)

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("codeRemoteLogin failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", apperr.New(apperr.Login, "codeRemoteLogin returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		IsSuccess   json.RawMessage `json:"isSuccess"`
		CallbackURL string          `json:"callbackURL"`
		ErrorCode   json.RawMessage `json:"errorCode"`
		ErrorDesc   string          `json:"errorDesc"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode codeRemoteLogin response: %w", err)
	}
	if success := trimJSON(out.IsSuccess); out.CallbackURL == "" || (success != "" && success != "1" && success != "true") {
		return "", apperr.New(apperr.Login, "codeRemoteLogin failed (code %s)", trimJSON(out.ErrorCode))
	}
	return out.CallbackURL, nil
}

func trimJSON(raw json.RawMessage) string {
	return strings.Trim(string(raw), `" `)
}

func (c *CloudClient) withJar(jar http.CookieJar) *http.Client {
	cp := *c.http
	cp.Jar = jar
	return &cp
}

func jarCookieHeader(jar http.CookieJar, baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	cookies := jar.Cookies(u)
	parts := make([]string, 0, len(cookies))
	for _, ck := range cookies {
		parts = append(parts, ck.Name+"="+ck.Value)
	}
	return strings.Join(parts, "; ")
}
