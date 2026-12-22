package source

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

func TestGalleryPageBoundaries(t *testing.T) {
	for _, scenario := range []string{"ok", "duplicate", "short", "changed", "missing metadata", "wrong album", "invalid result", "empty library"} {
		t.Run(scenario, func(t *testing.T) {
			var statsCalls, pages int
			c := NewCloud(auth.Session{Cookie: "session=ok"}, &http.Client{Transport: portalTransport(func(r *http.Request) *http.Response {
				reply := func(body string) *http.Response { return portalResponse(200, body) }
				var m map[string]any
				if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
					t.Fatal(err)
				}
				switch r.URL.Path {
				case homePath:
					return reply(`{"code":0,"userid":"user"}`)
				case "/album/galleryStatInfo":
					statsCalls++
					if scenario == "empty library" {
						return reply(`{"code":0,"photoNum":0,"videoNum":0}`)
					}
					if scenario == "changed" && statsCalls > 1 {
						return reply(`{"code":0,"photoNum":2,"videoNum":1,"fversion":2}`)
					}
					return reply(`{"code":0,"photoNum":2,"videoNum":1,"fversion":1}`)
				case "/album/getSimpleFile":
					pages++
					if m["type"] != float64(pages) || m["currentNum"] != float64(0) || m["count"] != float64(3-pages) || !strings.HasPrefix(m["traceId"].(string), "04118_02_") {
						t.Fatal("incorrect media page")
					}
					if scenario == "invalid result" {
						return reply(`{"resultCode":"123","fileList":[]}`)
					}
					if pages == 1 {
						return reply(`{"resultCode":"0","hasMore":false,"fileList":[{"uniqueId":"p","albumId":"a"},{"uniqueId":"q","albumId":"a"}]}`)
					}
					if scenario == "short" {
						return reply(`{"resultCode":0,"fileList":[]}`)
					}
					id := "v"
					if scenario == "duplicate" {
						id = "p"
					}
					return reply(fmt.Sprintf(`{"resultCode":"0","fileList":[{"uniqueId":%q,"albumId":"a"}]}`, id))
				case "/album/queryCloudFileName":
					if scenario == "missing metadata" {
						return reply(`{"code":0,"fileList":[]}`)
					}
					if pages == 1 {
						return reply(`{"code":0,"fileList":[{"albumId":"a","uniqueId":"q","fileName":"q.jpg","size":5},{"albumId":"a","uniqueId":"p","fileName":"p.jpg","size":6,"favorite":true,"createTime":1750000000000}]}`)
					}
					album := "a"
					if scenario == "wrong album" {
						album = "b"
					}
					return reply(fmt.Sprintf(`{"code":0,"fileList":[{"albumId":%q,"uniqueId":"v","fileName":"v.mp4","size":10,"fileType":"4"}]}`, album))
				default:
					t.Fatalf("unexpected call %s", r.URL.Path)
					return nil
				}
			})})
			first, next, err := c.ListAssets(t.Context(), "")
			if scenario == "empty library" {
				if err != nil || len(first) > 0 || next != "" || pages != 0 {
					t.Fatal("invalid empty library")
				}
				return
			}
			if scenario == "invalid result" || scenario == "missing metadata" {
				if err == nil {
					t.Fatal("accepted bad page")
				}
				return
			}
			if err != nil || len(first) != 2 || first[0].ID != "p" || first[0].TakenLocal == "" || first[0].Favorite == nil || !*first[0].Favorite || next != "2" {
				t.Fatalf("invalid photo page: %v", err)
			}
			last, next, err := c.ListAssets(t.Context(), next)
			if scenario != "ok" {
				if err == nil {
					t.Fatal("accepted inconsistent scan")
				}
				return
			}
			if err != nil || len(last) != 1 || last[0].Type != model.TypeVideo || next != "" || statsCalls != 2 {
				t.Fatalf("invalid video page: %v", err)
			}
		})
	}
}

func TestGalleryDownloadIsolation(t *testing.T) {
	c := NewCloud(auth.Session{Cookie: "private=secret", CSRFToken: "token"}, &http.Client{Transport: portalTransport(func(r *http.Request) *http.Response {
		if !strings.HasPrefix(r.UserAgent(), "Mozilla/5.0 ") {
			t.Error("missing browser User-Agent")
		}
		if r.URL.Hostname() == "cloud.huawei.com" {
			if r.Header.Get("CSRFToken") != "token" {
				t.Error("missing same-origin CSRF token")
			}
			if r.Header.Get("Cookie") != "private=secret" {
				t.Fatal("missing session")
			}
			if r.URL.Path == "/bad-range" {
				res := portalResponse(206, "bad")
				res.Header.Set("Content-Range", "bytes 0-2/3")
				return res
			}
			res := portalResponse(302, "")
			res.Header.Set("Location", "https://cdn.example.org/download")
			return res
		}
		if r.Header.Get("Cookie") != "" || r.Referer() != "" || r.Header.Get("CSRFToken") != "" {
			t.Fatal("session leaked to foreign host")
		}
		if r.Header.Get("Range") != "bytes=2-" {
			t.Fatal("missing requested range")
		}
		return portalResponse(200, "abcdef")
	})})
	jar, _ := cookiejar.New(nil)
	base, _ := url.Parse(auth.DefaultBaseURL)
	jar.SetCookies(base, []*http.Cookie{{Name: "private", Value: "secret"}})
	raw := "https://cloud.huawei.com:443/original?secret=neverlog"
	c.gallery = c.withJar(jar)
	for _, link := range []string{raw, "https://cdn.example.org/download"} {
		stream, err := c.download(t.Context(), link, 2)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(stream)
		stream.Close()
		if err != nil || string(b) != "cdef" {
			t.Fatal("range fallback failed")
		}
	}
	if _, err := c.download(t.Context(), "https://cloud.huawei.com/bad-range?secret=neverlog", 2); err == nil || strings.Contains(err.Error(), "neverlog") {
		t.Fatal("unsafe error or invalid range accepted")
	}
}

func TestGalleryRetriesTruncatedResponse(t *testing.T) {
	attempts := 0
	c := NewCloud(auth.Session{Cookie: "session=ok"}, &http.Client{Transport: portalTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == homePath {
			return portalResponse(200, `{"code":0,"userid":"user"}`)
		}
		attempts++
		if attempts == 1 {
			return portalResponse(200, `{"albumList":[`)
		}
		return portalResponse(200, `{"code":0,"albumList":[{"albumId":"a","albumName":"Photos","photoNum":1}]}`)
	})})
	albums, err := c.ListAlbums(t.Context())
	if err != nil || len(albums) != 1 || attempts != 2 {
		t.Fatalf("unexpected retries: %d %v", attempts, err)
	}
}

func TestGalleryRejectsOtherAccountBeforeDownload(t *testing.T) {
	c := NewCloud(auth.Session{AccountID: "a", Cookie: "session=ok"}, &http.Client{Transport: portalTransport(func(r *http.Request) *http.Response {
		t.Fatal("unexpected network call")
		return nil
	})})
	_, err := c.OpenStream(t.Context(), model.Resource{Locator: "album|id", SourceKey: "cloud:other"}, 0)
	if err == nil {
		t.Fatal("accepted an unrelated resource")
	}
}

func TestRefreshExpiredGalleryURL(t *testing.T) {
	links := 0
	client := NewCloud(auth.Session{AccountID: "u", Cookie: "session=ok"}, &http.Client{Transport: portalTransport(func(req *http.Request) *http.Response {
		switch req.URL.Path {
		case homePath:
			return portalResponse(200, `{"code":0,"userid":"u"}`)
		case "/album/queryCloudFileName":
			return portalResponse(200, `{"code":0,"fileList":[{"uniqueId":"p","albumId":"a","fileName":"photo.jpg","size":3}]}`)
		case "/proxyserver/driveFileProxy/preProcess":
			return portalResponse(200, `{"code":"0"}`)
		case "/album/getSingleUrl":
			links++
			return portalResponse(200, fmt.Sprintf(`{"code":0,"urlList":[{"uniqueId":"p","url":"https://cloud.huawei.com/link%d"}]}`, links))
		case "/link1":
			return portalResponse(403, "")
		case "/link2":
			return portalResponse(200, "abc")
		default:
			t.Fatal("unexpected request")
			return nil
		}
	})})
	stream, err := client.OpenStream(t.Context(), model.Resource{SourceKey: client.Key(), Locator: "a|p", Size: 3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil || string(data) != "abc" || links != 2 {
		t.Fatalf("refresh failed: %d links, %v", links, err)
	}
}
