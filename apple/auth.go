package apple

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/term"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/portpowered/go-icloud/pkg/dependencies/bridge"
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
	LoginKey   string         `json:"login_key,omitempty"`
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
	return fmt.Sprintf("apple-%x", sha256.Sum256([]byte(s.DSID)))
}

func trustedHost(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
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

func webHeaders(h http.Header, setup string) {
	origin := "https://www.icloud.com"
	if setup == setupChina {
		origin += ".cn"
	}
	h.Set("Origin", origin)
	h.Set("Referer", origin+"/")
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
	previous      session
}

type authClient struct {
	terminal       *os.File
	openSocket     bridge.OpenSocket
	http           *http.Client
	closeIdle      func()
	ep             authEndpoints
	clientID       string
	sessionID      string
	sessionToken   string
	accountCountry string
	scnt           string
	trustToken     string
}

func newAuthClient(rt http.RoundTripper, ep authEndpoints, clientID string) *authClient {
	jar, _ := cookiejar.New(nil)
	tr, closeIdle := cloud.CloneTransport(rt, 45*time.Second)
	if clientID == "" {
		clientID = "auth-" + uuid.NewString()
	}
	return &authClient{
		openSocket: openAppleSocket,
		ep:         ep,
		clientID:   clientID,
		closeIdle:  closeIdle,
		http: &http.Client{
			Transport: tr,
			Jar:       jar,
			Timeout:   45 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if via[0].URL.Path == "/setup/ws/1/accountLogin" {
					// Resolve only known regional endpoints and preserve POST.
					return http.ErrUseLastResponse
				}
				if len(via) >= 6 || !trustedHost(req.URL) {
					return errors.New("unexpected Apple redirect")
				}
				return nil
			},
		},
	}
}

func (a *authClient) authHeaders(h http.Header) {
	h.Set("User-Agent", authAgent)
	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	h.Set("X-Apple-Widget-Key", widgetKey)
	h.Set("X-Apple-OAuth-Client-Id", widgetKey)
	h.Set("X-Apple-OAuth-Client-Type", "firstPartyAuth")
	h.Set("X-Apple-OAuth-Response-Type", "code")
	h.Set("X-Apple-OAuth-Response-Mode", "web_message")
	h.Set("X-Apple-Domain-Id", "39")
	h.Set("X-Apple-Frame-Id", a.clientID)
	h.Set("X-Apple-OAuth-State", a.clientID)
	h.Set("X-Apple-OAuth-Redirect-URI", "https://www.icloud.com")
	h.Set("X-Apple-OAuth-Require-Grant-Code", "true")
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
	if acct, ok := dst.(*accountResponse); ok {
		acct.location = resp.Header.Get("Location")
	}
	if v := resp.Header.Get("X-Apple-ID-Account-Country"); v != "" {
		a.accountCountry = v
	}
	if v := resp.Header.Get("X-Apple-ID-Session-Id"); v != "" {
		a.sessionID = v
	}
	if v := resp.Header.Get("scnt"); v != "" {
		a.scnt = v
	}
	if v := resp.Header.Get("X-Apple-Session-Token"); v != "" {
		a.sessionToken = v
	}
	if v := resp.Header.Get("X-Apple-TwoSV-Trust-Token"); v != "" {
		a.trustToken = v
	}
	if dst != nil && resp.Body != nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return resp.StatusCode, errors.New("failed to read Apple sign-in response")
		}
		if page, ok := dst.(*[]byte); ok {
			*page = data
		} else if len(bytes.TrimSpace(data)) > 0 {
			_ = json.Unmarshal(data, dst)
		}
	}
	return resp.StatusCode, nil
}

func (a *authClient) authorize(ctx context.Context) error {
	params := url.Values{
		"frame_id": {a.clientID}, "iframeid": {a.clientID}, "state": {a.clientID},
		"client_id": {widgetKey}, "skVersion": {"7"}, "authVersion": {"latest"},
		"response_type": {"code"}, "response_mode": {"web_message"}, "redirect_uri": {"https://www.icloud.com"},
	}
	status, err := a.doJSON(ctx, http.MethodGet, a.ep.authBase+"/appleauth/auth/authorize/signin?"+params.Encode(), nil, func(h http.Header) {
		h.Set("User-Agent", authAgent)
		h.Set("Accept", "text/html")
	}, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("Apple sign-in initialization failed (HTTP %d)", status)
	}
	return nil
}

// Only expose numeric service codes. Messages can contain account details.
func serviceCode(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		value = string(raw)
	}
	n, err := strconv.ParseInt(value, 10, 32)
	if err != nil || n == 0 {
		return ""
	}
	return fmt.Sprintf(", Apple error %d", n)
}

func (a *authClient) readSecret(br *bufio.Reader, out io.Writer) (string, error) {
	if a.terminal != nil {
		b, err := term.ReadPassword(int(a.terminal.Fd()))
		fmt.Fprintln(out)
		defer clear(b)
		return string(b), err
	}
	line, err := br.ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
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
	loginKey := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(appleID))))
	if old := opts.previous; old.LoginKey == loginKey && old.SetupURL == a.ep.setupBase && old.TrustToken != "" {
		a.clientID = old.ClientID
		a.trustToken = old.TrustToken
	}
	if f, ok := reader.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		a.terminal = f
	}
	if err := a.authorize(ctx); err != nil {
		return session{}, err
	}
	srp, err := newSRPClient(appleID)
	if err != nil {
		return session{}, err
	}
	var initResp struct {
		ServiceErrors []struct {
			Code json.RawMessage `json:"code"`
		} `json:"serviceErrors"`
		ErrorCode json.RawMessage `json:"errorCode"`
		Iteration int             `json:"iteration"`
		Salt      string          `json:"salt"`
		Protocol  string          `json:"protocol"`
		B         string          `json:"b"`
		C         string          `json:"c"`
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
		code := initResp.ErrorCode
		if len(initResp.ServiceErrors) > 0 {
			code = initResp.ServiceErrors[0].Code
		}
		return session{}, fmt.Errorf("Apple SRP init failed (HTTP %d%s)", status, serviceCode(code))
	}
	salt, err := base64.StdEncoding.DecodeString(initResp.Salt)
	if err != nil {
		return session{}, errors.New("invalid SRP salt from Apple")
	}
	serverB, err := base64.StdEncoding.DecodeString(initResp.B)
	if err != nil {
		return session{}, errors.New("invalid SRP challenge from Apple")
	}
	if !opts.passwordStdin || a.terminal != nil {
		fmt.Fprint(opts.out, "Password: ")
	}
	password, err := a.readSecret(br, opts.out)
	if err != nil {
		return session{}, err
	}
	if password == "" {
		return session{}, errors.New("password is required")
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
	if a.trustToken != "" {
		completeBody["trustTokens"] = []string{a.trustToken}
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
	s, err := a.accountLogin(ctx)
	s.LoginKey = loginKey
	return s, err
}

type trustedPhone struct {
	ID int `json:"id"`
}

func (a *authClient) requestSMS(ctx context.Context) (trustedPhone, error) {
	var options struct {
		Phone        trustedPhone   `json:"trustedPhoneNumber"`
		Phones       []trustedPhone `json:"trustedPhoneNumbers"`
		Verification struct {
			Phone trustedPhone `json:"trustedPhoneNumber"`
		} `json:"phoneNumberVerification"`
	}
	base := a.ep.authBase + "/appleauth/auth"
	status, err := a.doJSON(ctx, http.MethodGet, base, nil, a.authHeaders, &options)
	if err != nil {
		return trustedPhone{}, err
	}
	if status != http.StatusOK {
		return trustedPhone{}, fmt.Errorf("Apple verification options unavailable (HTTP %d)", status)
	}
	phone := options.Phone
	if phone.ID == 0 {
		phone = options.Verification.Phone
	}
	if phone.ID == 0 && len(options.Phones) == 1 {
		phone = options.Phones[0]
	}
	if phone.ID <= 0 {
		return trustedPhone{}, errors.New("Apple did not provide a unique default trusted phone for SMS")
	}
	body := map[string]any{"phoneNumber": phone, "mode": "sms"}
	status, err = a.doJSON(ctx, http.MethodPut, base+"/verify/phone", body, a.authHeaders, nil)
	if err != nil {
		return trustedPhone{}, err
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return trustedPhone{}, fmt.Errorf("Apple SMS request failed (HTTP %d)", status)
	}
	return phone, nil
}

func (a *authClient) handle2FA(ctx context.Context, br *bufio.Reader, out io.Writer) error {
	path := "/appleauth/auth/verify/trusteddevice/securitycode"
	body := make(map[string]any)
	code := strings.TrimSpace(os.Getenv("APPLE_2FA_CODE"))
	if code == "" {
		fmt.Fprintln(out, "Check your trusted Apple devices and allow this sign-in if prompted.")
		device, err := a.startDevice(ctx)
		if device != nil {
			defer device.Close()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			fmt.Fprintln(out, "Warning:", err)
		}
		fmt.Fprint(out, "Enter the 6-digit Apple verification code or type sms to request a text on your default trusted phone: ")
		line, err := a.readSecret(br, out)
		if err != nil {
			return err
		}
		code = strings.TrimSpace(line)
		if strings.EqualFold(code, "sms") {
			if device != nil {
				device.Close()
			}
			phone, err := a.requestSMS(ctx)
			if err != nil {
				return err
			}
			path = "/appleauth/auth/verify/phone/securitycode"
			body["phoneNumber"], body["mode"] = phone, "sms"
			fmt.Fprint(out, "Enter the 6-digit SMS code: ")
			line, err = a.readSecret(br, out)
			if err != nil {
				return err
			}
			code = strings.TrimSpace(line)
		} else if device != nil {
			if !validCode(code) {
				return errors.New("expected a 6-digit Apple verification code")
			}
			verified, err := device.VerifyCode(ctx, code)
			if err != nil || !verified {
				return errors.New("Apple trusted-device verification failed")
			}
			return a.trust(ctx)
		}
	}
	if !validCode(code) {
		return errors.New("expected a 6-digit Apple verification code")
	}
	body["securityCode"] = map[string]string{"code": code}
	status, err := a.doJSON(ctx, http.MethodPost, a.ep.authBase+path, body, a.authHeaders, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return fmt.Errorf("Apple 2FA verification failed (HTTP %d)", status)
	}
	return a.trust(ctx)
}

func validCode(code string) bool { return len(code) == 6 && strings.Trim(code, "0123456789") == "" }

func (a *authClient) trust(ctx context.Context) error {
	status, err := a.doJSON(ctx, http.MethodGet, a.ep.authBase+"/appleauth/auth/2sv/trust", nil, a.authHeaders, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return fmt.Errorf("Apple 2FA trust step failed (HTTP %d)", status)
	}
	return nil
}

type accountResponse struct {
	Domain   string `json:"domainToUse"`
	location string
	DSInfo   struct {
		DSID string `json:"dsid"`
	} `json:"dsInfo"`
	WebServices struct {
		CKDatabaseWS struct {
			URL string `json:"url"`
		} `json:"ckdatabasews"`
	} `json:"webservices"`
}

func (r accountResponse) region() string {
	target := ""
	switch strings.ToLower(strings.TrimSpace(r.Domain)) {
	case "icloud.com":
		target = setupGlobal
	case "icloud.com.cn":
		target = setupChina
	case "":
	default:
		return ""
	}
	if r.location != "" {
		u, err := url.Parse(r.location)
		if err != nil || !trustedHost(u) || u.Path != "/setup/ws/1/accountLogin" {
			return ""
		}
		base := "https://" + strings.ToLower(u.Host)
		if (base != setupGlobal && base != setupChina) || (target != "" && target != base) {
			return ""
		}
		target = base
	}
	return target
}

func (a *authClient) accountLogin(ctx context.Context) (session, error) {
	var acct accountResponse
	headers := func(h http.Header) {
		h.Set("Accept", "application/json")
		h.Set("Content-Type", "application/json")
		webHeaders(h, a.ep.setupBase)
	}
	for attempt := 0; ; attempt++ {
		payload := map[string]any{
			"dsWebAuthToken": a.sessionToken,
			"extended_login": true,
		}
		if a.accountCountry != "" {
			payload["accountCountryCode"] = a.accountCountry
		}
		if a.trustToken != "" {
			payload["trustToken"] = a.trustToken
		}
		acct = accountResponse{}
		status, err := a.doJSON(ctx, http.MethodPost, a.ep.setupBase+"/setup/ws/1/accountLogin?clientBuildNumber=2500Build17&clientId="+url.QueryEscape(a.clientID), payload, headers, &acct)
		if err != nil {
			return session{}, err
		}
		if status == http.StatusFound {
			target := acct.region()
			if attempt != 0 || target == "" || target == a.ep.setupBase {
				return session{}, apperr.New(apperr.Login, "iCloud accountLogin returned an unknown or repeated region redirect (HTTP 302)")
			}
			a.ep.setupBase = target
			continue
		}
		if status != http.StatusOK {
			return session{}, apperr.New(apperr.Login, "iCloud accountLogin failed (HTTP %d)", status)
		}
		break
	}
	ckURL := strings.TrimRight(acct.WebServices.CKDatabaseWS.URL, "/")
	if acct.DSInfo.DSID == "" || ckURL == "" {
		return session{}, apperr.New(apperr.Login, "iCloud Photos web access is unavailable for this account; verify web data access and Advanced Data Protection settings")
	}
	u, err := url.Parse(ckURL)
	if err != nil || !trustedHost(u) {
		return session{}, errors.New("iCloud returned an untrusted CloudKit endpoint")
	}
	if u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return session{}, errors.New("iCloud returned an invalid CloudKit service origin")
	}
	// iCloud may include the default HTTPS port in webservices.ckdatabasews.url.
	ckURL = "https://" + u.Hostname()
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
