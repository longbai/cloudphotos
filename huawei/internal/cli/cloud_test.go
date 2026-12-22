package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/cli"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	gallery "github.com/longbai/cloudphotos/internal/gallery/cli"
)

type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func runCLIWithHTTP(t *testing.T, cfgDir string, client *http.Client, args ...string) (string, string, int, error) {
	t.Helper()
	if cfgDir != "" {
		t.Setenv("HOME", cfgDir)
		t.Setenv("USERPROFILE", cfgDir)
	}
	var out, errBuf bytes.Buffer
	app := &cli.App{App: gallery.App{Out: &out, Err: &errBuf}, HTTPClient: client}
	if client != nil {
		file := filepath.Join(cfgDir, "test-addresses.csv")
		if _, err := os.Stat(file); os.IsNotExist(err) {
			writeFile(t, file, []byte("name_zh,name_en,lat,lon\n西湖,West Lake,30.259,120.139\n"))
		}
		app.AddressFile = file
	}
	cmd := cli.NewRoot(app)
	cmd.SetArgs(append([]string{"--config-dir", cfgDir}, args...))
	err := cmd.Execute()
	return out.String(), errBuf.String(), apperr.Code(err), err
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestCloudPrivateAPIEndToEndAndOSXPhotosParity(t *testing.T) {
	img1 := []byte("cloud-original-photo-1-bytes")
	img2 := []byte("cloud-original-photo-2-bytes")
	var expired atomic.Bool
	var userID atomic.Value
	userID.Store("user-10001")
	var dlCalls atomic.Int32
	var rateLimitedOnce atomic.Bool

	const baseURL = "https://cloud.huawei.test"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expired.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/dl/p1" || r.URL.Path == "/dl/p2" {
			if !strings.Contains(r.Header.Get("Cookie"), "JSESSIONID=prepared") {
				t.Fatal("missing download session")
			}
			if rateLimitedOnce.CompareAndSwap(false, true) {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			data := img1
			if r.URL.Path == "/dl/p2" {
				data = img2
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		if !strings.Contains(r.Header.Get("Cookie"), "session=valid") || r.Header.Get("CSRFToken") != "tok123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/html/getHomeData":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":        "0",
				"userId":      userID.Load().(string),
				"accountName": "alice@example.com",
			})
		case "/album/queryAlbumInfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "0",
				"albumList": []map[string]any{
					{"albumId": "al-1", "albumName": "Camera", "photoNum": 2},
				},
			})
		case "/album/galleryStatInfo":
			w.Write([]byte(`{"code":0,"photoNum":2,"videoNum":0,"fversion":41}`))
		case "/album/getSimpleFile":
			var req struct {
				Offset int `json:"currentNum"`
				Kind   int `json:"type"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if req.Kind != 1 {
				t.Fatal("wrong media type")
			}
			id := "p1"
			if req.Offset == 1 {
				id = "p2"
			}
			json.NewEncoder(w).Encode(map[string]any{"resultCode": "0", "hasMore": false, "fileList": []map[string]any{{"uniqueId": id, "albumId": "al-1"}}})
		case "/album/queryCloudFileName":
			var req struct {
				Files []struct {
					ID string `json:"uniqueId"`
				} `json:"fileList"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			favTrue := true
			title := "Sunset"
			if req.Files[0].ID == "p1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":       "0",
					"nextCursor": "page-2",
					"hasMore":    true,
					"fileList": []map[string]any{
						{
							"uniqueId": "p1", "albumId": "al-1", "fileName": "IMG_1001.jpg", "fileType": "1",
							"shotTime": "2025-05-10T18:30:00+08:00",
							"latitude": 30.2741, "longitude": 120.1551,
							"size": len(img1), "sha256": sha256Hex(img1), "quality": "original",
							"favorite": &favTrue, "title": &title,
							"keywords": []string{"sunset"}, "persons": []string{"Alice"},
							"places": []string{"Zhejiang Hangzhou"}, "labels": []string{"sky"},
							"albumIds": []string{"al-1"},
						},
					},
				})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":    "0",
					"hasMore": false,
					"fileList": []map[string]any{
						{
							"uniqueId": "p2", "albumId": "al-1", "fileName": "IMG_1002.jpg", "fileType": "1",
							"shotTime": "2025-05-11T09:00:00+08:00",
							"size":     len(img2), "sha256": sha256Hex(img2), "quality": "original",
							"albumIds": []string{"al-1"},
						},
					},
				})
			}
		case "/proxyserver/driveFileProxy/preProcess":
			if !strings.HasPrefix(r.Header.Get("x-hw-trace-id"), "04101_02_") {
				t.Fatal("missing download trace")
			}
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "prepared", Path: "/"})
			w.Write([]byte(`{"code":"0"}`))
		case "/album/getSingleUrl":
			dlCalls.Add(1)
			var req struct {
				Files []struct {
					ID string `json:"uniqueId"`
				} `json:"fileList"`
				Type string `json:"type"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if req.Type != "0" || !strings.Contains(r.Header.Get("Cookie"), "JSESSIONID=prepared") {
				t.Fatal("expected prepared original")
			}
			id := req.Files[0].ID
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "urlList": []map[string]any{{"uniqueId": id, "url": baseURL + ":443/dl/" + id + "?sig=secret-signature"}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	client := &http.Client{Transport: handlerTransport{h: handler}}

	cfg := t.TempDir()

	// 1. Login with cookie (CSRFToken auto-extracted)
	out, _, code, err := runCLIWithHTTP(t, cfg, client, "auth", "login", "--base-url", baseURL, "--cookie", "session=valid; CSRFToken=tok123", "--json")
	if code != 0 {
		t.Fatalf("auth login failed (code %d): %v", code, err)
	}
	if !strings.Contains(out, "al***@example.com") {
		t.Fatalf("expected masked account in auth login output, got: %s", out)
	}

	// 2. auth status --verify
	if _, _, code, err := runCLIWithHTTP(t, cfg, client, "auth", "status", "--verify"); code != 0 {
		t.Fatalf("auth status failed: %v", err)
	}

	// 3. scan (multi-page cloud enumeration)
	if _, _, code, err := runCLIWithHTTP(t, cfg, client, "scan"); code != 0 {
		t.Fatalf("cloud scan failed (code %d): %v", code, err)
	}
	if dlCalls.Load() != 3 {
		t.Fatalf("want two photo probes with one 429 retry and no repeated reads, got %d calls", dlCalls.Load())
	}

	// 4. osxphotos facet commands & location/place/person queries
	for _, sub := range []string{"keywords", "persons", "places", "labels"} {
		out, _, code, err := runCLIWithHTTP(t, cfg, client, sub, "--json")
		if code != 0 {
			t.Fatalf("%s failed (code %d): %v", sub, code, err)
		}
		if !strings.Contains(out, `"count": 1`) {
			t.Fatalf("expected count 1 in %s output, got: %s", sub, out)
		}
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"query", "--location", "--json"}, `"id": "p1"`},
		{[]string{"query", "--no-location", "--json"}, `"id": "p2"`},
		{[]string{"query", "--place", "hangzhou", "--json"}, `"id": "p1"`},
		{[]string{"query", "--no-place", "--json"}, `"id": "p2"`},
		{[]string{"query", "--person", "Alice", "--json"}, `"id": "p1"`},
	} {
		out, _, code, err := runCLIWithHTTP(t, cfg, client, tc.args...)
		if code != 0 {
			t.Fatalf("%v failed (code %d): %v", tc.args, code, err)
		}
		if !strings.Contains(out, `"count": 1`) || !strings.Contains(out, tc.want) {
			t.Fatalf("%v unexpected output: %s", tc.args, out)
		}
	}

	// 5. Export with --sidecar json --sidecar xmp --touch-file (handles 429 retry transparently)
	dest := filepath.Join(t.TempDir(), "cloud-export")
	out, _, code, err = runCLIWithHTTP(t, cfg, client, "export", dest, "--sidecar", "json", "--sidecar", "xmp", "--touch-file", "--json")
	if code != 0 {
		t.Fatalf("cloud export failed (code %d): %v", code, err)
	}
	var exp struct {
		Summary struct {
			Written         int `json:"written"`
			SidecarsWritten int `json:"sidecars_written"`
		} `json:"summary"`
	}
	_ = json.Unmarshal([]byte(out), &exp)
	if exp.Summary.Written != 2 || exp.Summary.SidecarsWritten != 4 {
		t.Fatalf("expected 2 media + 4 sidecars (2 json + 2 xmp), got %+v", exp.Summary)
	}

	// Verify XMP sidecar content
	xmpBytes, err := os.ReadFile(filepath.Join(dest, "2025", "05", "IMG_1001.jpg.xmp"))
	if err != nil {
		t.Fatalf("missing XMP sidecar: %v", err)
	}
	xmp := string(xmpBytes)
	for _, want := range []string{
		"2025-05-10T18:30:00+08:00",
		"<xmp:Rating>5</xmp:Rating>",
		"Sunset",
		"Alice",
		"Hangzhou",
		"sunset",
	} {
		if !strings.Contains(xmp, want) {
			t.Fatalf("XMP sidecar missing %q:\n%s", want, xmp)
		}
	}

	// Verify --touch-file set exact capture mtime
	fi, err := os.Stat(filepath.Join(dest, "2025", "05", "IMG_1001.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	wantTime, _ := time.Parse(time.RFC3339, "2025-05-10T18:30:00+08:00")
	if !fi.ModTime().Equal(wantTime) {
		t.Fatalf("expected mtime %v, got %v", wantTime, fi.ModTime())
	}

	// Repeat --update with --sidecar json,xmp --touch-file -> 0 writes!
	out, _, code, err = runCLIWithHTTP(t, cfg, client, "export", dest, "--sidecar", "json,xmp", "--touch-file", "--update", "--json")
	if code != 0 {
		t.Fatalf("repeat cloud --update failed: %v", err)
	}
	exp.Summary.Written, exp.Summary.SidecarsWritten = 0, 0
	_ = json.Unmarshal([]byte(out), &exp)
	if exp.Summary.Written != 0 || exp.Summary.SidecarsWritten != 0 {
		t.Fatalf("expected 0 writes on repeat --update, got %+v", exp.Summary)
	}

	// 6. Verify offline (independent of cloud)
	if _, _, code, err := runCLIWithHTTP(t, t.TempDir(), client, "verify", dest); code != 0 {
		t.Fatalf("verify failed (code %d): %v", code, err)
	}

	// 7. Silent account switching must be rejected with exit 2
	userID.Store("user-99999")
	_, _, code, _ = runCLIWithHTTP(t, cfg, client, "auth", "login", "--base-url", baseURL, "--cookie", "session=valid; CSRFToken=tok123")
	if code != apperr.Usage {
		t.Fatalf("expected exit 2 on account switch, got %d", code)
	}
	userID.Store("user-10001")

	// 8. Expired session returns exit 3
	expired.Store(true)
	_, _, code, _ = runCLIWithHTTP(t, cfg, client, "scan")
	if code != apperr.Login {
		t.Fatalf("expected exit 3 on expired session, got %d", code)
	}

	// 9. Logout deletes session but preserves catalog & backups
	if _, _, code, err := runCLIWithHTTP(t, cfg, client, "auth", "logout"); code != 0 {
		t.Fatalf("auth logout failed: %v", err)
	}
	if _, _, code, _ := runCLIWithHTTP(t, cfg, client, "auth", "status"); code != apperr.Login {
		t.Fatalf("expected exit 3 after logout, got %d", code)
	}
	if _, _, code, err := runCLIWithHTTP(t, cfg, client, "query", "--count"); code != 0 {
		t.Fatalf("query should still work offline after logout: %v", err)
	}
}

func TestTerminalQRLogin(t *testing.T) {
	const baseURL = "https://cloud.huawei.com"
	var starts, polls atomic.Int32

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			w.Write([]byte(`<input id="initifreameUrl" value="https://id1.cloud.huawei.com/CAS/portal/cloudIframeLogin.html?lang=zh-cn&amp;service=https%3A%2F%2Fcloud.huawei.com%3A443%2Fothers%2Flogin.action">`))
		case "/CAS/IDM_W/ajaxHandler/login/getPageInfo":
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "test", Path: "/CAS"})
			w.Write([]byte(`{"isSuccess":1,"pageToken":"token","pageTokenKey":"key","localInfo":{"getqrContent":"https://id1.cloud.huawei.com/DimensionalCode/getqrInfo?appID=com.huawei.hwidweb&reqClientType=700"}}`))
		case "/DimensionalCode/getqrInfo":
			if r.FormValue("reqClientType") != "700" {
				t.Fatal("wrong QR client type")
			}
			if r.URL.Host != "id1.cloud.huawei.com" {
				t.Fatalf("unexpected CAS host %s", r.URL.Host)
			}

			s := starts.Add(1)
			qcode := "QrCode_test_" + string(rune('0'+s))
			http.SetCookie(w, &http.Cookie{Name: "qRCode", Value: qcode, Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"qrCode":       qcode,
				"content":      baseURL + "/qrcode/login.jsp?qRCode=" + qcode,
				"pollInterval": 1,
				"expiredTime":  "181000", "qrCodeCreateTime": 1000,
			})
		case "/DimensionalCode/async":
			if _, err := r.Cookie("qRCode"); err != nil {
				t.Fatal(err)
			}
			n := polls.Add(1)
			switch n {
			case 1:
				// 103000201 = Huawei QR expired -> triggers automatic refresh (#2).
				_ = json.NewEncoder(w).Encode(map[string]any{"resultCode": "103000201"})
			case 2:
				// 103000202 = Huawei QR scanned.
				_ = json.NewEncoder(w).Encode(map[string]any{"resultCode": "103000202"})
			default:
				// 0 = confirmed on phone.
				_ = json.NewEncoder(w).Encode(map[string]any{
					"resultCode":  "0",
					"userID":      "user-qr-1",
					"siteID":      "5",
					"accountType": "0",
					"code":        "auth-code-xyz",
					"userAccount": "bob@example.com",
					"opType":      "0",
				})
			}
		case "/CAS/IDM_W/ajaxHandler/codeRemoteLogin":
			if _, err := r.Cookie("JSESSIONID"); err != nil || r.FormValue("pageToken") != "token" || r.FormValue("pageTokenKey") != "key" || r.FormValue("appID") != "com.huawei.hwidweb" || r.FormValue("clientID") != "4805300" {
				t.Fatal("missing CAS state")
			}
			if r.FormValue("service") != baseURL+":443/others/login.action" || r.FormValue("qrCode") != "QrCode_test_2" || r.FormValue("code") != "auth-code-xyz" {
				t.Fatal("incorrect exchange form")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"isSuccess":   "1",
				"callbackURL": baseURL + ":443/others/login.action?ticket=ST-123",
			})
		case "/others/login.action":
			http.Redirect(w, r, "https://oauth-login.cloud.huawei.com/oauth2/v3/authorize?client_id=4805300", 302)
		case "/oauth2/v3/authorize", "/oauth2/v3/loginCallback":
			w.WriteHeader(200)
		case "/oauth2/ajax/getLoginWay":
			if r.FormValue("client_id") != "4805300" || r.Header.Get("interfaceVersion") != "v3" {
				t.Fatal("missing OAuth parameters")
			}
			w.Write([]byte(`{"isSuccess":"true","loginInteractInfo":{"cas":{"casLoginRedirectUrl":"https://id1.cloud.huawei.com/CAS/remoteLogin"}}}`))
		case "/CAS/remoteLogin":
			http.Redirect(w, r, "https://oauth-login1.cloud.huawei.com/oauth2/v3/loginCallback?ticket=abc&display=page", 302)
		case "/oauth2/ajax/login":
			if r.FormValue("ticket") != "abc" || r.URL.Query().Get("display") != "page" {
				t.Fatal("wrong OAuth login form")
			}
			w.Write([]byte(`{"isSuccess":"true","code":"https://cloud.huawei.com/homeTransit?code=abc"}`))
		case "/homeTransit":
			if r.Referer() != "" {
				t.Fatal("callback ticket leaked via referer")
			}
			http.Redirect(w, r, baseURL+"/home", 302)
		case "/home":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "qr-ok", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "CSRFToken", Value: "qr-csrf", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/album/queryAlbumInfo":
			w.Write([]byte(`{"code":0,"albumList":[]}`))
		case "/album/galleryStatInfo":
			w.Write([]byte(`{"code":0,"photoNum":0,"videoNum":0}`))
		case "/html/getCommonParam":
			w.Header().Set("CSRFToken", "renewed")
			w.Write([]byte(`{"code":0,"lang":"zh-cn"}`))
		case "/html/getHomeData":
			if strings.Contains(r.Header.Get("Cookie"), "qRCode") || !strings.Contains(r.Header.Get("Cookie"), "session=qr-ok") || r.Header.Get("CSRFToken") != "renewed" || !strings.Contains(r.Header.Get("Cookie"), "shareToken=renewed") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":        "0",
				"userid":      "user-qr-1",
				"accountName": "bob@example.com",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	client := &http.Client{Transport: handlerTransport{h: handler}}
	cfg := t.TempDir()

	out, errOut, code, err := runCLIWithHTTP(t, cfg, client, "auth", "login", "--json")
	if code != 0 {
		t.Fatalf("QR login failed (code %d): %v\nstderr:\n%s", code, err, errOut)
	}
	if starts.Load() != 2 || !strings.Contains(errOut, "refreshed (#2)") {
		t.Fatalf("expected QR code auto-refresh (#2), starts=%d stderr:\n%s", starts.Load(), errOut)
	}
	if strings.Contains(errOut, "QrCode_test") || !strings.Contains(errOut, "█") || !strings.Contains(errOut, "QR code scanned") {
		t.Fatalf("expected rendered terminal QR code and scanned notice on stderr, got:\n%s", errOut)
	}
	if !strings.Contains(out, `"logged_in": true`) || !strings.Contains(out, "bo***@example.com") {
		t.Fatalf("unexpected QR login stdout:\n%s", out)
	}
	if _, _, code, err := runCLIWithHTTP(t, cfg, client, "auth", "status", "--verify"); code != 0 {
		t.Fatalf("auth status after QR login failed: %v", err)
	}
}

func TestQRFailures(t *testing.T) {
	for _, tc := range []struct{ name, poll, want string }{
		{"unexpected code", `{"resultCode":999}`, "999"},
		{"missing ticket", `{"resultCode":0}`, "missing Huawei login callback"},
		{"foreign callback", `{"resultCode":0,"callbackURL":"https://example.org/?ticket=secret"}`, "unexpected login callback"},
		{"callback error", `{"resultCode":0,"callbackURL":"/fail?ticket=secret"}`, "HTTP 403"},
		{"foreign redirect", `{"resultCode":0,"callbackURL":"/redirect"}`, "HTTP 302"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := t.TempDir()
			client := &http.Client{Transport: handlerTransport{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Host != "cloud.huawei.test" {
					t.Fatal("foreign request")
				}
				switch r.URL.Path {
				case "/DimensionalCode/getqrInfo":
					w.Write([]byte(`{"content":"secret","qrCode":"abc"}`))
				case "/DimensionalCode/async":
					w.Write([]byte(tc.poll))
				case "/fail":
					w.WriteHeader(403)
				case "/redirect":
					http.Redirect(w, r, "https://example.org/?ticket=secret", 302)
				default:
					t.Fatalf("unexpected request %s", r.URL.Path)
				}
			})}}
			out, stderr, code, err := runCLIWithHTTP(t, cfg, client, "auth", "login", "--qr", "--qr-png", "--base-url", "https://cloud.huawei.test")
			if code != apperr.Login || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(out+stderr+err.Error(), "secret") {
				t.Fatalf("unexpected result %d %v", code, err)
			}
			_, rest, ok := strings.Cut(stderr, "Open QR image: ")
			path, _, _ := strings.Cut(rest, "\n")
			if _, err := os.Stat(path); !ok || !os.IsNotExist(err) {
				t.Fatal("missing image path or image not cleaned up")
			}
			if _, err := os.Stat(filepath.Join(cfg, "session.json")); !os.IsNotExist(err) {
				t.Fatal("saved invalid credentials")
			}
		})
	}
}
