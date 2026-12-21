package source

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/auth"
)

type portalTransport func(*http.Request) *http.Response

func (f portalTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func portalResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestHomePortalRequests(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(auth.DefaultBaseURL + homePath)
	jar.SetCookies(u, []*http.Cookie{{Name: "CSRFToken", Value: "old", Path: "/"}})
	client := &http.Client{Jar: jar, Transport: portalTransport(func(r *http.Request) *http.Response {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json;charset=utf-8" {
			t.Fatal("wrong request encoding")
		}
		for k, v := range map[string]string{"x-hw-device-category": "Web", "x-hw-device-type": "7", "x-hw-client-mode": "frontend", "x-hw-os-brand": "Web"} {
			if r.Header.Get(k) != v {
				t.Fatalf("invalid %s", k)
			}
		}
		var payload map[string]string
		if json.NewDecoder(r.Body).Decode(&payload) != nil || !regexp.MustCompile(`^00001_02_[0-9]{10}_[1-9]{8}$`).MatchString(payload["traceId"]) {
			t.Fatal("missing or malformed JSON traceId")
		}
		if r.URL.Path == commonPath {
			if r.Header.Get("CSRFToken") != "" {
				t.Fatal("used obsolete token for bootstrap")
			}
			resp := portalResponse(200, `{"code":0}`)
			resp.Header.Set("CSRFToken", "a+/b=")
			return resp
		}
		if r.URL.Path != homePath || r.Header.Get("x-hw-trace-id") != payload["traceId"] {
			t.Fatal("trace IDs differ")
		}
		if r.Header.Get("CSRFToken") != "a%2B%2Fb%3D" {
			t.Fatal("wrong token encoding")
		}
		resp := portalResponse(200, `{"code":0,"userid":1234567890123456789,"isLogin":"1"}`)
		resp.Header.Set("CSRFToken", "rotated")
		return resp
	})}
	if err := initCloudHome(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	c := NewCloud(auth.Session{Cookie: jarCookieHeader(jar, u.String())}, client)
	user, err := c.VerifySession(t.Context())
	if err != nil || user.UserID != "1234567890123456789" {
		t.Fatalf("identity error: %v", err)
	}
	cookie, csrf := c.SessionCredentials()
	if csrf != "rotated" || auth.ExtractCSRF(cookie) != "rotated" {
		t.Fatal("lost token rotation")
	}
}

func TestPortalRejectsInvalidSessions(t *testing.T) {
	for _, test := range []struct {
		status int
		body   string
	}{
		{200, `{"code":-1,"info":"illegal param","userid":"123"}`},
		{200, `{"code":0,"isLogin":"false","userid":"123"}`},
		{200, `{"code":0,"userid":"other"}`},
		{200, `{"code":0,"accountName":"mask"}`},
		{401, `{"code":0,"userid":"123"}`},
		{415, ""}, {200, "<html>"}, {200, `{"userid":"123"}`},
	} {
		c := NewCloud(auth.Session{AccountID: "123", Cookie: "session=original"}, &http.Client{Transport: portalTransport(func(r *http.Request) *http.Response {
			return portalResponse(test.status, test.body)
		})})
		if _, err := c.VerifySession(t.Context()); apperr.Code(err) != apperr.Login {
			t.Errorf("accepted invalid session HTTP %d: %v", test.status, err)
		}
	}
}
