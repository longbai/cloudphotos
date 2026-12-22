package apple2

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
)

const (
	authBaseDefault = "https://idmsa.apple.com"
	setupGlobal     = "https://setup.icloud.com"
	setupChina      = "https://setup.icloud.com.cn"
	widgetKey       = "d39ba9916b7251055b22c7f910e2ea796ee65e98b2ddecea8f5dde8d9d1a815d"
)

type session struct {
	DSID       string         `json:"dsid"`
	CKURL      string         `json:"ck_url"`
	SetupURL   string         `json:"setup_url"`
	ClientID   string         `json:"client_id"`
	TrustToken string         `json:"trust_token,omitempty"`
	Cookies    []*http.Cookie `json:"cookies"`
}

func (s session) valid() bool {
	if s.DSID == "" || s.CKURL == "" || s.ClientID == "" || len(s.Cookies) == 0 {
		return false
	}
	u, err := url.Parse(s.CKURL)
	return err == nil && trustedHost(u)
}

func (s session) key() string {
	return fmt.Sprintf("apple2-%x", sha256.Sum256([]byte(s.DSID)))
}

func trustedHost(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "apple.com" || strings.HasSuffix(h, ".apple.com") ||
		h == "icloud.com" || strings.HasSuffix(h, ".icloud.com") ||
		h == "icloud.com.cn" || strings.HasSuffix(h, ".icloud.com.cn") ||
		h == "icloud-content.com" || strings.HasSuffix(h, ".icloud-content.com") ||
		h == "icloud-content.com.cn" || strings.HasSuffix(h, ".icloud-content.com.cn")
}

type authEndpoints struct {
	authBase  string
	setupBase string
}

func defaultEndpoints(china bool) authEndpoints {
	setup := setupGlobal
	if china {
		setup = setupChina
	}
	return authEndpoints{authBase: authBaseDefault, setupBase: setup}
}

type loginOpts struct {
	appleID       string
	passwordStdin bool
	china         bool
	in            io.Reader
	out           io.Writer
	ep            authEndpoints
}

type authClient struct {
	http       *http.Client
	closeIdle  func()
	ep         authEndpoints
	clientID   string
	sessionID  string
	scnt       string
	trustToken string
}

func newAuthClient(rt http.RoundTripper, ep authEndpoints, clientID string) *authClient {
	jar, _ := cookiejar.New(nil)
	tr, closeIdle := cloud.CloneTransport(rt, 45*time.Second)
	if clientID == "" {
		clientID = "auth-" + uuid.NewString()
	}
	return &authClient{
		ep:        ep,
		clientID:  clientID,
		closeIdle: closeIdle,
		http: &http.Client{
			Transport: tr,
			Jar:       jar,
			Timeout:   45 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 || !trustedHost(req.URL) {
					return errors.New("unexpected Apple redirect")
				}
				return nil
			},
		},
	}
}

func (a *authClient) authHeaders(h http.Header) {
	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	h.Set("X-Apple-Widget-Key", widgetKey)
	h.Set("X-Apple-OAuth-Client-Id", widgetKey)
	h.Set("X-Apple-OAuth-Client-Type", "firstPartyAuth")
	h.Set("X-Apple-OAuth-Response-Type", "code")
	h.Set("X-Apple-OAuth-Response-Mode", "web_message")
	h.Set("X-Apple-Domain-Id", "39")
	h.Set("X-Apple-Frame-Id", a.clientID)
	h.Set("Origin", "https://www.icloud.com")
	h.Set("Referer", "https://www.icloud.com/")
	if a.sessionID != "" {
		h.Set("X-Apple-ID-Session-Id", a.sessionID)
	}
	if a.scnt != "" {
		h.Set("scnt", a.scnt)
	}
}

func (a *authClient) doJSON(ctx context.Context, method, rawURL string, body any, setHeaders func(http.Header), dst any) (int, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, r)
	if err != nil || !trustedHost(req.URL) {
		return 0, errors.New("invalid Apple sign-in URL")
	}
	if setHeaders != nil {
		setHeaders(req.Header)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, errors.New("Apple sign-in network request failed")
	}
	defer resp.Body.Close()
	if v := resp.Header.Get("X-Apple-ID-Session-Id"); v != "" {
		a.sessionID = v
	}
	if v := resp.Header.Get("scnt"); v != "" {
		a.scnt = v
	}
	if v := resp.Header.Get("X-Apple-Session-Token"); v != "" {
		a.sessionID = v
	}
	if v := resp.Header.Get("X-Apple-TwoSV-Trust-Token"); v != "" {
		a.trustToken = v
	}
	if dst != nil && resp.Body != nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return resp.StatusCode, errors.New("failed to read Apple sign-in response")
		}
		if len(bytes.TrimSpace(data)) > 0 {
			_ = json.Unmarshal(data, dst)
		}
	}
	return resp.StatusCode, nil
}

func (a *authClient) login(ctx context.Context, opts loginOpts) (session, error) {
	defer a.closeIdle()
	reader := opts.in
	if reader == nil {
		reader = os.Stdin
	}
	br := bufio.NewReader(reader)
	appleID := strings.TrimSpace(opts.appleID)
	if appleID == "" {
		fmt.Fprint(opts.out, "Apple ID: ")
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return session{}, err
		}
		appleID = strings.TrimSpace(line)
	}
	if appleID == "" {
		return session{}, errors.New("Apple ID is required")
	}
	var password string
	if opts.passwordStdin {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return session{}, err
		}
		password = strings.TrimRight(line, "\r\n")
	} else {
		fmt.Fprint(opts.out, "Password (input via --password-stdin recommended): ")
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return session{}, err
		}
		password = strings.TrimRight(line, "\r\n")
	}
	if password == "" {
		return session{}, errors.New("password is required")
	}

	srp, err := newSRPClient(appleID)
	if err != nil {
		return session{}, err
	}
	var initResp struct {
		Iteration int    `json:"iteration"`
		Salt      string `json:"salt"`
		Protocol  string `json:"protocol"`
		B         string `json:"b"`
		C         string `json:"c"`
	}
	initBody := map[string]any{
		"a":           base64.StdEncoding.EncodeToString(srp.publicBytes()),
		"accountName": appleID,
		"protocols":   []string{"s2k", "s2k_fo"},
	}
	status, err := a.doJSON(ctx, http.MethodPost, a.ep.authBase+"/appleauth/auth/signin/init", initBody, a.authHeaders, &initResp)
	if err != nil {
		return session{}, err
	}
	if status != http.StatusOK || initResp.Salt == "" || initResp.B == "" || initResp.C == "" {
		return session{}, fmt.Errorf("Apple SRP init failed (HTTP %d)", status)
	}
	salt, err := base64.StdEncoding.DecodeString(initResp.Salt)
	if err != nil {
		return session{}, errors.New("invalid SRP salt from Apple")
	}
	serverB, err := base64.StdEncoding.DecodeString(initResp.B)
	if err != nil {
		return session{}, errors.New("invalid SRP challenge from Apple")
	}
	m1, m2, err := srp.computeProofs(password, initResp.Protocol, salt, serverB, initResp.Iteration)
	if err != nil {
		return session{}, err
	}
	completeBody := map[string]any{
		"accountName": appleID,
		"rememberMe":  true,
		"m1":          base64.StdEncoding.EncodeToString(m1),
		"m2":          base64.StdEncoding.EncodeToString(m2),
		"c":           initResp.C,
	}
	status, err = a.doJSON(ctx, http.MethodPost, a.ep.authBase+"/appleauth/auth/signin/complete?isRememberMeEnabled=true", completeBody, a.authHeaders, nil)
	if err != nil {
		return session{}, err
	}
	if status == http.StatusConflict {
		if err := a.handle2FA(ctx, br, opts.out); err != nil {
			return session{}, err
		}
	} else if status != http.StatusOK {
		return session{}, fmt.Errorf("Apple sign-in rejected (HTTP %d)", status)
	}
	return a.accountLogin(ctx)
}

func (a *authClient) handle2FA(ctx context.Context, br *bufio.Reader, out io.Writer) error {
	code := strings.TrimSpace(os.Getenv("APPLE2_2FA_CODE"))
	if code == "" {
		fmt.Fprint(out, "Enter the 6-digit Apple two-factor verification code: ")
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		code = strings.TrimSpace(line)
	}
	if len(code) != 6 {
		return errors.New("expected a 6-digit Apple verification code")
	}
	status, err := a.doJSON(ctx, http.MethodPost, a.ep.authBase+"/appleauth/auth/verify/trusteddevice/securitycode", map[string]any{
		"securityCode": map[string]string{"code": code},
	}, a.authHeaders, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return fmt.Errorf("Apple 2FA verification failed (HTTP %d)", status)
	}
	status, err = a.doJSON(ctx, http.MethodGet, a.ep.authBase+"/appleauth/auth/2sv/trust", nil, a.authHeaders, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return fmt.Errorf("Apple 2FA trust step failed (HTTP %d)", status)
	}
	return nil
}

func (a *authClient) accountLogin(ctx context.Context) (session, error) {
	var acct struct {
		DSInfo struct {
			DSID string `json:"dsid"`
		} `json:"dsInfo"`
		WebServices struct {
			CKDatabaseWS struct {
				URL string `json:"url"`
			} `json:"ckdatabasews"`
		} `json:"webservices"`
	}
	headers := func(h http.Header) {
		h.Set("Accept", "application/json")
		h.Set("Content-Type", "application/json")
		h.Set("Origin", "https://www.icloud.com")
		h.Set("Referer", "https://www.icloud.com/")
	}
	payload := map[string]any{
		"dsWebAuthToken": a.sessionID,
		"extended_login": true,
	}
	if a.trustToken != "" {
		payload["trustToken"] = a.trustToken
	}
	status, err := a.doJSON(ctx, http.MethodPost, a.ep.setupBase+"/setup/ws/1/accountLogin?clientBuildNumber=2500Build17&clientId="+url.QueryEscape(a.clientID), payload, headers, &acct)
	if err != nil {
		return session{}, err
	}
	if status != http.StatusOK {
		return session{}, apperr.New(apperr.Login, "iCloud accountLogin failed (HTTP %d); ensure 'Access iCloud Data on the Web' is enabled", status)
	}
	ckURL := strings.TrimRight(acct.WebServices.CKDatabaseWS.URL, "/")
	if acct.DSInfo.DSID == "" || ckURL == "" {
		return session{}, apperr.New(apperr.Login, "iCloud Photos web access is unavailable for this account; verify web data access and Advanced Data Protection settings")
	}
	u, err := url.Parse(ckURL)
	if err != nil || !trustedHost(u) {
		return session{}, errors.New("iCloud returned an untrusted CloudKit endpoint")
	}
	var saved []*http.Cookie
	seen := map[string]bool{}
	for _, raw := range []string{ckURL + "/", a.ep.setupBase + "/"} {
		cu, err := url.Parse(raw)
		if err != nil {
			continue
		}
		for _, ck := range a.http.Jar.Cookies(cu) {
			key := ck.Name + "\x00" + ck.Domain + "\x00" + ck.Path
			if seen[key] {
				continue
			}
			seen[key] = true
			saved = append(saved, &http.Cookie{
				Name:   ck.Name,
				Value:  ck.Value,
				Domain: ck.Domain,
				Path:   ck.Path,
				Secure: ck.Secure,
			})
		}
	}
	s := session{
		DSID:       acct.DSInfo.DSID,
		CKURL:      ckURL,
		SetupURL:   a.ep.setupBase,
		ClientID:   a.clientID,
		TrustToken: a.trustToken,
		Cookies:    saved,
	}
	if !s.valid() {
		return session{}, errors.New("incomplete iCloud session credentials")
	}
	return s, nil
}
