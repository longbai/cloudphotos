package apple

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestAccountRegion(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		name, from, domain, location, to string
		loop                             bool
	}{
		{"global", setupChina, "iCloud.com", "", setupGlobal, false},
		{"mainland", setupGlobal, "iCloud.com.cn", "", setupChina, false},
		{"location", setupGlobal, "", setupChina + "/setup/ws/1/accountLogin", setupChina, false},
		{"invalid", setupChina, "icloud.com.example.org", "", "", false},
		{"same", setupChina, "icloud.com.cn", "", "", false},
		{"untrusted", setupGlobal, "icloud.com.cn", "https://example.org/setup/ws/1/accountLogin", "", false},
		{"loop", setupGlobal, "icloud.com.cn", "", setupChina, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				base, origin := tc.from, "https://www.icloud.com"
				if calls > 1 {
					base = tc.to
				}
				if base == setupChina {
					origin += ".cn"
				}
				if calls > 2 || "https://"+r.Host != base || r.Method != "POST" || r.Header.Get("Origin") != origin || r.Header.Get("Referer") != origin+"/" {
					t.Fatal("unexpected regional login request")
				}
				var data map[string]any
				if json.NewDecoder(r.Body).Decode(&data) != nil || data["dsWebAuthToken"] != "test" || (calls == 2 && data["accountCountryCode"] != "CHN") {
					t.Fatal("missing login data")
				}
				h := make(http.Header)
				if calls == 1 || tc.loop {
					h.Set("X-Apple-ID-Account-Country", "CHN")
					if tc.location != "" {
						h.Set("Location", tc.location)
					}
					return jsonResp(302, h, map[string]string{"domainToUse": tc.domain}), nil
				}
				h.Set("Set-Cookie", "test=value; Path=/; Secure")
				return jsonResp(200, h, map[string]any{"dsInfo": map[string]string{"dsid": "123"}, "webservices": map[string]any{"ckdatabasews": map[string]string{"url": "https://ckdatabasews.icloud.com"}}}), nil
			})
			a := newAuthClient(rt, defaultEndpoints(tc.from == setupChina), "test")
			defer a.closeIdle()
			a.sessionToken = "test"
			s, err := a.accountLogin(t.Context())
			want := 1
			if tc.to != "" {
				want = 2
			}
			if calls != want || (err == nil) != (tc.to != "" && !tc.loop) || (err == nil && s.SetupURL != tc.to) {
				t.Fatalf("unexpected result after %d requests: %v", calls, err)
			}
		})
	}
}
