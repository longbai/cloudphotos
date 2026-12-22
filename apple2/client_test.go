package apple2

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, h http.Header, body any) *http.Response {
	if h == nil {
		h = make(http.Header)
	}
	h.Set("Content-Type", "application/json")
	data, _ := json.Marshal(body)
	return &http.Response{
		StatusCode:    status,
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: int64(len(data)),
	}
}

func makeJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestTrustedHost(t *testing.T) {
	allowed := []string{
		"https://idmsa.apple.com/appleauth/auth/signin/init",
		"https://setup.icloud.com/setup/ws/1/accountLogin",
		"https://setup.icloud.com.cn/setup/ws/1/accountLogin",
		"https://p123-ckdatabasews.icloud.com/database/1",
		"https://cvws.icloud-content.com/S/abc",
		"https://cvws.icloud-content.com.cn/S/abc",
	}
	for _, raw := range allowed {
		u, _ := url.Parse(raw)
		if !trustedHost(u) {
			t.Errorf("expected %s to be trusted", raw)
		}
	}
	rejected := []string{
		"http://idmsa.apple.com/a",
		"https://user:pass@idmsa.apple.com/a",
		"https://idmsa.apple.com:8443/a",
		"https://evil.example.com/a",
		"https://noticloud.com/a",
	}
	for _, raw := range rejected {
		u, _ := url.Parse(raw)
		if trustedHost(u) {
			t.Errorf("expected %s to be rejected", raw)
		}
	}
}

func TestLogin2FAAndLogout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPLE2_2FA_CODE", "123456")

	var (
		dsid       = "100001"
		sawVerify  bool
		sawTrust   bool
		ckQueryHit bool
		mediaData  = []byte("hello-icloud-original-data")
		thumbJPEG  = makeJPEG(t)
	)
	salt := []byte("0123456789abcdef")

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "idmsa.apple.com":
			switch r.URL.Path {
			case "/appleauth/auth/signin/init":
				h := make(http.Header)
				h.Set("X-Apple-ID-Session-Id", "sess-1")
				h.Set("scnt", "scnt-1")
				return jsonResp(http.StatusOK, h, map[string]any{
					"iteration": 1000,
					"salt":      base64.StdEncoding.EncodeToString(salt),
					"protocol":  "s2k_fo",
					"b":         base64.StdEncoding.EncodeToString(padN(big.NewInt(12345))),
					"c":         "c-token",
				}), nil
			case "/appleauth/auth/signin/complete":
				h := make(http.Header)
				h.Set("X-Apple-Session-Token", "sess-token-1")
				return jsonResp(http.StatusConflict, h, map[string]any{"authType": "hsa2"}), nil
			case "/appleauth/auth/verify/trusteddevice/securitycode":
				sawVerify = true
				return jsonResp(http.StatusNoContent, nil, nil), nil
			case "/appleauth/auth/2sv/trust":
				sawTrust = true
				h := make(http.Header)
				h.Set("X-Apple-TwoSV-Trust-Token", "trust-1")
				return jsonResp(http.StatusOK, h, map[string]any{}), nil
			}
		case "setup.icloud.com":
			if r.URL.Path == "/setup/ws/1/accountLogin" {
				h := make(http.Header)
				h.Add("Set-Cookie", "X-APPLE-WEBAUTH-TOKEN=tok; Domain=.icloud.com; Path=/; Secure")
				return jsonResp(http.StatusOK, h, map[string]any{
					"dsInfo": map[string]any{"dsid": dsid},
					"webservices": map[string]any{
						"ckdatabasews": map[string]any{
							"url": "https://p123-ckdatabasews.icloud.com",
						},
					},
				}), nil
			}
		case "p123-ckdatabasews.icloud.com":
			if r.URL.Path == ckPhotosPrefix+"/zones/list" {
				return jsonResp(http.StatusOK, nil, map[string]any{"zones": []any{}}), nil
			}
			if r.URL.Path == ckPhotosPrefix+"/records/query" {
				ckQueryHit = true
				var req map[string]any
				_ = json.NewDecoder(r.Body).Decode(&req)
				q, _ := req["query"].(map[string]any)
				switch q["recordType"] {
				case "CPLAlbumByPositionLive":
					return jsonResp(http.StatusOK, nil, map[string]any{
						"records": []any{
							map[string]any{
								"recordName": "album-1",
								"recordType": "CPLAlbum",
								"fields": map[string]any{
									"albumNameEnc": map[string]any{"value": base64.StdEncoding.EncodeToString([]byte("Trips"))},
								},
							},
						},
					}), nil
				case "CPLAssetAndMasterByAssetDateWithoutHiddenOrDeleted":
					loc, _ := json.Marshal(map[string]float64{"lat": 31.23, "lon": 121.47})
					return jsonResp(http.StatusOK, nil, map[string]any{
						"records": []any{
							map[string]any{
								"recordName":      "master-1",
								"recordType":      "CPLMaster",
								"recordChangeTag": "tag-1",
								"fields": map[string]any{
									"filenameEnc":    map[string]any{"value": base64.StdEncoding.EncodeToString([]byte("IMG_0001.JPG"))},
									"resOriginalRes": map[string]any{"value": map[string]any{"downloadURL": "https://cvws.icloud-content.com/orig/1", "size": len(mediaData)}},
								},
							},
							map[string]any{
								"recordName":      "asset-1",
								"recordType":      "CPLAsset",
								"recordChangeTag": "atag-1",
								"fields": map[string]any{
									"masterRef":   map[string]any{"value": "master-1"},
									"assetDate":   map[string]any{"value": 1700000000000},
									"isFavorite":  map[string]any{"value": 1},
									"locationEnc": map[string]any{"value": base64.StdEncoding.EncodeToString(loc)},
								},
							},
						},
					}), nil
				case "CPLAsset":
					return jsonResp(http.StatusOK, nil, map[string]any{
						"records": []any{
							map[string]any{
								"recordName": "asset-1",
								"recordType": "CPLAsset",
								"fields": map[string]any{
									"resOriginalRes":  map[string]any{"value": map[string]any{"downloadURL": "https://cvws.icloud-content.com/orig/1", "size": len(mediaData)}},
									"resJPEGThumbRes": map[string]any{"value": map[string]any{"downloadURL": "https://cvws.icloud-content.com/thumb/1", "size": len(thumbJPEG)}},
								},
							},
						},
					}), nil
				}
			}
		case "cvws.icloud-content.com":
			if r.URL.Path == "/orig/1" {
				if rng := r.Header.Get("Range"); rng != "" {
					var start, end int
					_, _ = fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
					if end >= len(mediaData) {
						end = len(mediaData) - 1
					}
					part := mediaData[start : end+1]
					h := make(http.Header)
					h.Set("Content-Type", "application/octet-stream")
					h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(mediaData)))
					h.Set("Content-Length", strconv.Itoa(len(part)))
					return &http.Response{StatusCode: http.StatusPartialContent, Header: h, Body: io.NopCloser(bytes.NewReader(part)), ContentLength: int64(len(part))}, nil
				}
				h := make(http.Header)
				h.Set("Content-Type", "application/octet-stream")
				h.Set("Content-Length", strconv.Itoa(len(mediaData)))
				return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(bytes.NewReader(mediaData)), ContentLength: int64(len(mediaData))}, nil
			}
			if r.URL.Path == "/thumb/1" {
				h := make(http.Header)
				h.Set("Content-Type", "image/jpeg")
				h.Set("Content-Length", strconv.Itoa(len(thumbJPEG)))
				return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(bytes.NewReader(thumbJPEG)), ContentLength: int64(len(thumbJPEG))}, nil
			}
		}
		return jsonResp(http.StatusNotFound, nil, map[string]any{}), nil
	})

	cfgDir := filepath.Join(home, "cfg")
	var out, errBuf bytes.Buffer
	cmd := command(&out, &errBuf, rt, strings.NewReader("pw\n"), defaultEndpoints(false))
	cmd.SetArgs([]string{"--config-dir", cfgDir, "auth", "login", "--apple-id", "user@example.com", "--password-stdin", "--skip-scan"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("auth login failed: %v\nstderr: %s", err, errBuf.String())
	}
	if !sawVerify || !sawTrust {
		t.Fatalf("expected 2FA verify and trust steps, got verify=%v trust=%v", sawVerify, sawTrust)
	}

	sessPath := filepath.Join(cfgDir, "session.json")
	info, err := os.Stat(sessPath)
	if err != nil {
		t.Fatalf("session.json missing: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}

	// Account mismatch must fail with apperr.Mismatch.
	dsid = "999999"
	cmd = command(&out, &errBuf, rt, strings.NewReader("pw\n"), defaultEndpoints(false))
	cmd.SetArgs([]string{"--config-dir", cfgDir, "auth", "login", "--apple-id", "other@example.com", "--password-stdin", "--skip-scan"})
	err = cmd.Execute()
	if apperr.Code(err) != apperr.Mismatch {
		t.Fatalf("expected Mismatch error, got %v (code=%v)", err, apperr.Code(err))
	}
	dsid = "100001"

	// Direct gallery checks: albums, assets, OpenStream (full & range), Previews.
	var s session
	raw, _ := os.ReadFile(sessPath)
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("unmarshal session: %v", err)
	}
	g, err := newGallery(s, rt)
	if err != nil {
		t.Fatalf("newGallery: %v", err)
	}
	defer g.Close()

	albums, err := g.ListAlbums(context.Background())
	if err != nil || len(albums) != 1 || albums[0].Name != "Trips" {
		t.Fatalf("ListAlbums unexpected: %+v, err=%v", albums, err)
	}
	assets, next, err := g.ListAssets(context.Background(), "")
	if err != nil || next != "" || len(assets) != 1 {
		t.Fatalf("ListAssets unexpected: len=%d next=%q err=%v", len(assets), next, err)
	}
	if assets[0].Latitude == nil || *assets[0].Latitude != 31.23 || assets[0].Favorite == nil || !*assets[0].Favorite {
		t.Fatalf("unexpected asset metadata: %+v", assets[0])
	}
	res := assets[0].Resources[0]

	rc, err := g.OpenStream(context.Background(), res, 0)
	if err != nil {
		t.Fatalf("OpenStream full: %v", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, mediaData) {
		t.Fatalf("OpenStream full mismatch: %q", got)
	}

	rc, err = g.OpenStream(context.Background(), res, 6)
	if err != nil {
		t.Fatalf("OpenStream range: %v", err)
	}
	got, _ = io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, mediaData[6:]) {
		t.Fatalf("OpenStream range mismatch: %q", got)
	}

	// EOF at exact file size.
	rc, err = g.OpenStream(context.Background(), res, res.Size)
	if err != nil {
		t.Fatalf("OpenStream EOF: %v", err)
	}
	got, _ = io.ReadAll(rc)
	rc.Close()
	if len(got) != 0 {
		t.Fatalf("expected empty body at EOF, got %d bytes", len(got))
	}

	previews, err := g.Previews(context.Background(), []model.Resource{res, {SourceKey: g.key, Locator: "missing"}}, false)
	if err != nil {
		t.Fatalf("Previews: %v", err)
	}
	if len(previews) != 2 || len(previews[0].Data) == 0 || previews[0].Err != nil || previews[1].Err == nil {
		t.Fatalf("Previews unexpected: len=%d p0err=%v p1err=%v", len(previews), previews[0].Err, previews[1].Err)
	}
	if !ckQueryHit {
		t.Fatal("expected CloudKit query to be executed")
	}

	// Logout removes session.json.
	out.Reset()
	errBuf.Reset()
	cmd = command(&out, &errBuf, rt, strings.NewReader(""), defaultEndpoints(false))
	cmd.SetArgs([]string{"--config-dir", cfgDir, "auth", "logout"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("auth logout failed: %v", err)
	}
	if _, err := os.Stat(sessPath); !os.IsNotExist(err) {
		t.Fatalf("expected session.json removed, err=%v", err)
	}
}

func TestPaginationStallAndIgnoredRange(t *testing.T) {
	s := session{
		DSID:     "100002",
		CKURL:    "https://p123-ckdatabasews.icloud.com",
		SetupURL: "https://setup.icloud.com",
		ClientID: "auth-test",
		Cookies:  []*http.Cookie{{Name: "X-APPLE-WEBAUTH-TOKEN", Value: "tok", Domain: ".icloud.com", Path: "/", Secure: true}},
	}
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "p123-ckdatabasews.icloud.com" {
			return jsonResp(http.StatusOK, nil, map[string]any{
				"records":            []any{},
				"continuationMarker": "loop-marker",
			}), nil
		}
		if r.URL.Host == "cvws.icloud-content.com" {
			if r.URL.Path == "/redirect" {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://evil.example.com/file"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			// Ignore Range header and return 200 OK instead of 206.
			return &http.Response{
				StatusCode:    http.StatusOK,
				Header:        http.Header{"Content-Type": []string{"application/octet-stream"}},
				Body:          io.NopCloser(strings.NewReader("0123456789")),
				ContentLength: 10,
			}, nil
		}
		return jsonResp(http.StatusNotFound, nil, map[string]any{}), nil
	})
	g, err := newGallery(s, rt)
	if err != nil {
		t.Fatalf("newGallery: %v", err)
	}
	defer g.Close()

	if _, err := g.ListAlbums(context.Background()); err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Fatalf("expected album pagination stall error, got %v", err)
	}
	if _, marker, err := g.ListAssets(context.Background(), ""); err != nil || marker != "loop-marker" {
		t.Fatalf("first ListAssets page unexpected: marker=%q err=%v", marker, err)
	}
	if _, _, err := g.ListAssets(context.Background(), "loop-marker"); err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Fatalf("expected asset pagination stall error, got %v", err)
	}
	if _, err := g.openURL(context.Background(), "https://cvws.icloud-content.com/file", 10, 2, 10); err == nil {
		t.Fatal("expected error when server ignores Range header")
	}
	if _, err := g.openURL(context.Background(), "https://cvws.icloud-content.com/redirect", 10, 0, 10); err == nil {
		t.Fatal("expected error on untrusted redirect")
	}
}
