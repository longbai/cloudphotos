package baidu

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skip2/go-qrcode"
)

func TestDirectLogin(t *testing.T) {
	t.Setenv("CLOUDPHOTOS_CHROME", "/invalid")
	png, err := qrcode.Encode("test-only", qrcode.Medium, 256)
	if err != nil {
		t.Fatal(err)
	}
	p := newPassportLogin(fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "passport.baidu.com" || r.URL.Scheme != "https" {
			t.Fatal("unexpected origin")
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v2/api/getqrcode":
			if q.Get("tpl") != "netdisk" {
				t.Fatal("wrong product")
			}
			fmt.Fprint(w, `{"errno":0,"sign":"demo","imgurl":"passport.baidu.com/v2/api/qrcode?sign=demo"}`)
		case "/v2/api/qrcode":
			w.Write(png)
		case "/channel/unicast":
			if q.Get("channel_id") != "demo" {
				t.Fatal("wrong channel")
			}
			fmt.Fprint(w, `{"errno":0,"channel_v":"{\"status\":0,\"v\":\"test-ticket\"}"}`)
		case "/v3/login/main/qrbdusslogin":
			if q.Get("bduss") != "test-ticket" {
				t.Fatal("confirmation missing")
			}
			http.SetCookie(w, &http.Cookie{Name: "BDUSS", Value: "mock", Domain: ".baidu.com", Path: "/", Secure: true})
		case "/v3/login/api/auth/":
			http.SetCookie(w, &http.Cookie{Name: "unrelated", Value: "ignore", Domain: ".baidu.com", Path: "/"})
		default:
			t.Fatal("unexpected request")
		}
	}))
	var out bytes.Buffer
	s, err := p.login(t.Context(), &out)
	if err != nil || s.Cookies["BDUSS"] != "mock" || len(s.Cookies) != 1 {
		t.Fatalf("invalid login: %v", err)
	}
	if !strings.Contains(out.String(), "█") || strings.Contains(out.String(), "test-ticket") {
		t.Fatal("unexpected login output")
	}
}

func TestPhoneConfirmation(t *testing.T) {
	for _, c := range []struct {
		body            string
		scanned, failed bool
	}{
		{`{"status":1,"v":"ignored"}`, true, false},
		{`{"status":2}`, false, true},
		{`{"status":0}`, false, true},
		{`{"v":"missing-status"}`, false, true},
	} {
		ticket, scanned, err := confirmation([]byte(c.body))
		if ticket != "" || scanned != c.scanned || (err != nil) != c.failed {
			t.Errorf("unexpected result for %s", c.body)
		}
	}
}

func TestRejectForeignQR(t *testing.T) {
	p := newPassportLogin(fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/api/getqrcode" {
			t.Fatal("unexpected image request")
		}
		fmt.Fprint(w, `{"errno":0,"sign":"demo","imgurl":"other.example/v2/api/qrcode?sign=demo"}`)
	}))
	if _, err := p.show(t.Context(), &bytes.Buffer{}); err == nil {
		t.Fatal("accepted untrusted image")
	}
}

func TestQRRotation(t *testing.T) {
	for _, scanned := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			png, err := qrcode.Encode("test-only", qrcode.Medium, 256)
			if err != nil {
				t.Fatal(err)
			}
			issued := 0
			p := newPassportLogin(fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v2/api/getqrcode":
					issued++
					fmt.Fprintf(w, `{"errno":0,"sign":"%d","imgurl":"passport.baidu.com/v2/api/qrcode?sign=%d"}`, issued, issued)
				case "/v2/api/qrcode":
					w.Write(png)
				case "/channel/unicast":
					if r.URL.Query().Get("channel_id") != fmt.Sprint(issued) {
						t.Fatal("old channel")
					}
					if scanned {
						fmt.Fprint(w, `{"errno":0,"channel_v":{"status":1}}`)
					} else {
						fmt.Fprint(w, `{"errno":1}`)
					}
				default:
					t.Fatal("unexpected request")
				}
			}))
			ctx, cancel := context.WithTimeout(t.Context(), 95*time.Second)
			defer cancel()
			if _, err := p.login(ctx, io.Discard); err != context.DeadlineExceeded {
				t.Fatalf("unexpected error: %v", err)
			}
			if scanned && issued != 1 || !scanned && issued != 2 {
				t.Fatalf("scanned=%v issued=%d", scanned, issued)
			}
		})
	}
}
