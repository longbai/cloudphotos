package baidu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/gallery/testdata"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeHTTP(handler http.HandlerFunc) transport {
	return func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler(rec, r)
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	}
}

func TestCameraWorkflow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := filepath.Join(home, "account")
	book := filepath.Join(home, "addresses.csv")
	if err := os.WriteFile(book, []byte("name_zh,name_en,lat,lon\n测试,Test,10,20\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const a = "/来自: A/DCIM/Camera"
	const b = "/来自：B/DCIM/Camera"
	photo := append(testdata.CameraFixture(), make([]byte, source.MetadataWindow)...)
	var probes, downloads atomic.Int32
	bad := false
	account := 7
	server := fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("not read-only")
		}
		if _, err := r.Cookie("BDUSS"); err != nil {
			t.Error("missing session")
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/gettemplatevariable":
			fmt.Fprintf(w, `{"errno":0,"result":{"uk":%d}}`, account)
		case "/api/list":
			var files []entry
			switch q.Get("dir") {
			case "/":
				files = []entry{{Path: "/来自: A", Dir: 1}, {Path: "/来自：B", Dir: 1}, {Path: "/Other", Dir: 1}, {Path: "/来自: C", Dir: 1}}
			case a:
				if bad {
					fmt.Fprint(w, `{"errno":-1}`)
					return
				}
				files = []entry{{ID: "9007199254740993", Path: a + "/shot.jpg", Size: int64(len(photo)), MD5: "one"}, {Path: a + "/other", Dir: 1}, {Path: a + "/text.txt"}}
			case b:
				files = []entry{{ID: "22", Path: b + "/shot.jpg", Size: 4, MD5: "two"}}
			case "/来自: C/DCIM/Camera":
				fmt.Fprint(w, `{"errno":-9}`)
				return
			default:
				t.Errorf("escaped camera scope: %s", q.Get("dir"))
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"errno": 0, "list": files})
		case "/rest/2.0/pcs/file":
			w.Header().Set("Content-Type", "application/octet-stream")
			if q.Get("method") != "download" {
				t.Error("unexpected PCS operation")
			}
			if q.Get("path") == b+"/shot.jpg" {
				probes.Add(1)
				w.Write([]byte("none"))
				return
			}
			if q.Get("path") != a+"/shot.jpg" {
				t.Error("unexpected media path")
			}
			if r.Header.Get("Range") != "" {
				if r.Header.Get("Range") != "bytes=0-131071" {
					t.Error("wrong read size")
				}
				probes.Add(1)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-131071/%d", len(photo)))
				w.WriteHeader(206)
				w.Write(photo[:source.MetadataWindow])
				return
			}
			downloads.Add(1)
			w.Write(photo)
		case "/rest/2.0/pcs/thumbnail":
			if q.Get("method") != "generate" {
				t.Error("unexpected thumbnail")
			}
			jpeg.Encode(w, image.NewGray(image.Rect(0, 0, 4, 4)), nil)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	var browser bool
	sign := func(_ context.Context, _ io.Writer, _ string, visible bool) (session, error) {
		browser = visible
		return session{Cookies: map[string]string{"BDUSS": "mock"}}, nil
	}
	run := func(ok bool, args ...string) string {
		t.Helper()
		var out, log bytes.Buffer
		cmd := command(&out, &log, sign, server)
		cmd.SetArgs(append([]string{"--config-dir", cfg, "--profile", "test", "--address-file", book}, args...))
		cmd.SilenceErrors = true
		if err := cmd.ExecuteContext(t.Context()); ok != (err == nil) {
			t.Fatalf("%v: %v %s", args, err, log.String())
		}
		return strings.TrimSpace(out.String())
	}
	run(true, "auth", "login")
	if browser {
		t.Fatal("default login opened a window")
	}
	run(true, "auth", "login", "--browser", "--skip-scan")
	if !browser {
		t.Fatal("missing browser fallback")
	}
	file := filepath.Join(cfg, "profiles", "test", "session.json")
	st, err := os.Stat(file)
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatal("session permissions")
	}
	run(true, "auth", "status")
	if run(true, "query", "--count") != "2" || run(true, "uuid", "--album", "A") != "9007199254740993" {
		t.Fatal("device isolation")
	}
	out := run(true, "query", "--json", "--details", "--album", "A")
	if !strings.Contains(out, `"lens_model": "Prime"`) || !strings.Contains(out, `"camera_model": "Cam"`) {
		t.Fatal(out)
	}
	db, err := catalog.Open(cfg, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	err = db.DB.QueryRow("SELECT COUNT(*) FROM assets WHERE camera_model='Cam' AND lens_model='Prime' AND aperture=1.7 AND focal_length_35mm=52 AND digital_zoom_ratio=2 AND latitude IS NULL").Scan(&count)
	db.Close()
	if err != nil || count != 1 {
		t.Fatal(count, err)
	}
	run(true, "thumb", "--album", "A", "--json")
	run(true, "thumb", "--album", "A", "--local-only")
	dest := t.TempDir()
	run(true, "export", dest, "--album", "A", "--original-only")
	run(true, "verify", dest)
	if probes.Load() != 2 || downloads.Load() != 1 {
		t.Fatal("repeated metadata reads", probes.Load(), downloads.Load())
	}
	bad = true
	run(false, "scan")
	if run(true, "query", "--count") != "2" {
		t.Fatal("lost prior snapshot")
	}
	account++
	run(false, "auth", "login", "--skip-scan")
	run(false, "query", "--count")
	run(true, "auth", "logout")
	if _, err = os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("logout did not clear session")
	}
}

func TestRestrictResources(t *testing.T) {
	c := newClient(session{}, fakeHTTP(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected request") }))
	c.key = "test"
	for _, loc := range []string{"/Other/DCIM/Camera/a.jpg", "/来自: A/DCIM/Camera/../a.jpg", "/来自: A/DCIM/Camera/sub/a.jpg", "/来自: A/DCIM/Camera/a.txt", "/来自: A/DCIM/Camera//a.jpg"} {
		r := model.Resource{SourceKey: "test", Role: model.RoleOriginal, Name: filepath.Base(loc), Locator: loc, Size: 1}
		if _, err := c.OpenStream(t.Context(), r, 0); err == nil {
			t.Fatal(loc)
		}
	}
}

func TestPagingAndStalledListing(t *testing.T) {
	const root = "/来自：Phone"
	const album = root + "/DCIM/Camera"
	for _, stall := range []bool{false, true} {
		c := newClient(session{}, fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			var files []entry
			if q.Get("dir") == "/" {
				files = []entry{{Dir: 1, Path: root}}
			} else if q.Get("dir") == album && (q.Get("page") == "1" || stall) {
				for i := range pageSize {
					files = append(files, entry{Path: fmt.Sprintf("%s/%d.txt", album, i)})
				}
			} else if q.Get("page") == "2" {
				files = []entry{{ID: "19", Path: album + "/old.mov", Size: 1024, Modified: 1}}
			} else {
				t.Fatal("unexpected page")
			}
			json.NewEncoder(w).Encode(map[string]any{"errno": 0, "list": files})
		}))
		if _, err := c.ListAlbums(t.Context()); err != nil {
			t.Fatal(err)
		}
		xs, cursor, err := c.ListAssets(t.Context(), "")
		if err != nil || cursor == "" || len(xs) != 0 {
			t.Fatal("stopped on filtered first page")
		}
		xs, cursor, err = c.ListAssets(t.Context(), cursor)
		if stall {
			if err == nil {
				t.Fatal("accepted repeated page")
			}
		} else if err != nil || cursor != "" || len(xs) != 1 || xs[0].Type != model.TypeVideo {
			t.Fatal("lost second page")
		}
	}
}

func TestRangeAndRedirect(t *testing.T) {
	r := model.Resource{SourceKey: "test", Locator: "/来自: A/DCIM/Camera/a.jpg", Role: model.RoleOriginal, Size: 10, Name: "a.jpg"}
	c := newClient(session{Cookies: map[string]string{"BDUSS": "test"}}, fakeHTTP(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Range") != "bytes=5-9" {
			t.Error("wrong range")
		}
		if req.URL.Hostname() == "pcs.baidu.com" {
			http.Redirect(w, req, "https://cdn.baidupcs.com/media", 302)
			return
		}
		if req.Header.Get("Cookie") != "" {
			t.Fatal("login cookie forwarded to CDN")
		}
		w.Header().Set("Content-Range", "bytes 5-9/10")
		w.WriteHeader(206)
		w.Write([]byte("56789"))
	}))
	c.key = "test"
	body, err := c.OpenStream(t.Context(), r, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if b, err := io.ReadAll(body); err != nil || string(b) != "56789" {
		t.Fatal("incorrect resumed stream")
	}
	c.http.Transport = fakeHTTP(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("0123456789")) })
	if _, err = c.OpenStream(t.Context(), r, 5); err == nil {
		t.Fatal("accepted ignored range")
	}
}

func TestNoLocalOrDriveCommands(t *testing.T) {
	for _, args := range [][]string{{"import", "some-folder"}, {"scan", "--source", "some-folder"}, {"upload"}, {"mkdir"}, {"download", "/Other/file.jpg"}, {"delete"}} {
		cmd := command(io.Discard, io.Discard, nil, fakeHTTP(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected request") }))
		cmd.SetArgs(args)
		cmd.SilenceErrors = true
		if err := cmd.ExecuteContext(t.Context()); err == nil {
			t.Fatal("accepted", args)
		}
	}
}

func TestMediaDenialHitCode(t *testing.T) {
	c := newClient(session{}, fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error_code":31326,"error_msg":"private text, hitcode:119"}`)
	}))
	_, err := c.request(pcsFile, nil, userAgent).Open(t.Context(), 262144, 0, 131072)
	if err == nil || apperr.Code(err) == apperr.Login || !strings.Contains(err.Error(), "hitcode 119") || strings.Contains(err.Error(), "private text") {
		t.Fatal("expected only numeric denial details")
	}
}

func TestMediaDenialIsNotAnExpiredSession(t *testing.T) {
	c := newClient(session{}, fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error_code":31045,"error_msg":"private text"}`)
	}))
	c.key = "test"
	r := model.Resource{SourceKey: "test", Locator: "/来自: A/DCIM/Camera/a.jpg", Role: model.RoleOriginal, Size: 10, Name: "a.jpg"}
	_, err := c.OpenStream(t.Context(), r, 0)
	if err == nil || apperr.Code(err) == apperr.Login || !strings.Contains(err.Error(), "31045") || strings.Contains(err.Error(), "private text") {
		t.Fatal("wrong error", err)
	}
}

func TestMediaNoCredentialsOnExternalRedirect(t *testing.T) {
	c := newClient(session{Cookies: map[string]string{"BDUSS": "mock"}}, fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Hostname() != "pcs.baidu.com" {
			t.Fatal("request left Baidu")
		}
		http.Redirect(w, r, "https://invalid.example/secret", 302)
	}))
	c.key = "test"
	r := model.Resource{SourceKey: "test", Locator: "/来自: A/DCIM/Camera/a.jpg", Role: model.RoleOriginal, Size: 10, Name: "a.jpg"}
	_, err := c.OpenStream(t.Context(), r, 0)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe redirect error", err)
	}
}

func TestOriginalUserAgentByFileSize(t *testing.T) {
	for _, size := range []int64{(50 << 20) - 1, 50 << 20, (50 << 20) + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			c := newClient(session{}, fakeHTTP(func(w http.ResponseWriter, r *http.Request) {
				ua := r.UserAgent()
				if size <= 50<<20 && ua != userAgent || size > 50<<20 && !strings.HasPrefix(ua, "cloudphotos (Go; ") {
					t.Errorf("unexpected UA %q", ua)
				}
				if r.Header.Get("Range") != "bytes=0-1" {
					t.Fatal("wrong metadata range")
				}
				if r.URL.Hostname() == "pcs.baidu.com" {
					http.Redirect(w, r, "https://cdn.baidupcs.com/media", 302)
					return
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-1/%d", size))
				w.WriteHeader(http.StatusPartialContent)
				w.Write([]byte("ab"))
			}))
			c.key = "test"
			r := model.Resource{SourceKey: c.key, Locator: "/来自: A/DCIM/Camera/a.mp4", Role: model.RoleOriginal, Size: size, Name: "a.mp4"}
			body, err := c.original(t.Context(), r, 0, 2)
			if err != nil {
				t.Fatal(err)
			}
			body.Close()
		})
	}
}
