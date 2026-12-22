package xiaomi

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

func fakeGallery(t *testing.T, handler http.HandlerFunc) *gallery {
	t.Helper()
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		handler(w, r)
		return w.Result(), nil
	})
	return &gallery{key: "test", client: newClient(rt), media: &http.Client{Transport: rt, CheckRedirect: mediaRedirect}}
}

func TestAlbumPages(t *testing.T) {
	g := fakeGallery(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gallery/album/full" {
			fmt.Fprint(w, `{"code":0,"data":{"albums":[{"albumId":1000,"name":"Camera"},{"albumId":2000,"name":"Trips"}]}}`)
			return
		}
		q := r.URL.Query()
		id := q.Get("albumId") + q.Get("pageNum")
		fmt.Fprintf(w, `{"code":0,"data":{"isLastPage":%t,"galleries":[{"id":"%s","fileName":"test.heic","size":18,"sha1":"revision","exifInfo":{"dateTime":"2025:01:02 03:04:05","GPSLatitude":"1/1,30/1,0/1","GPSLatitudeRef":"S","GPSLongitude":"2/1,0/1,0/1","GPSLongitudeRef":"E"}}]}}`, id != "10000", id)
	})
	ctx := t.Context()
	albums, err := g.ListAlbums(ctx)
	if err != nil || len(albums) != 2 {
		t.Fatalf("albums: %v", err)
	}
	cursor := ""
	for i, id := range []string{"10000", "10001", "20000"} {
		rows, next, err := g.ListAssets(ctx, cursor)
		if err != nil || len(rows) != 1 || rows[0].ID != id || (next == "") != (i == 2) {
			t.Fatalf("page %d: %v", i, err)
		}
		a := rows[0]
		if a.AlbumIDs[0] != id[:4] || a.Type != model.TypePhoto || a.TakenLocal != "2025-01-02T03:04:05" || a.Latitude == nil || *a.Latitude != -1.5 || a.Longitude == nil || *a.Longitude != 2 {
			t.Fatal("incorrect photo metadata")
		}
		rs, err := g.ListResources(ctx, id)
		if err != nil || len(rs) != 1 || rs[0].Version != "revision" {
			t.Fatal("missing original")
		}
		cursor = next
	}
}

func TestIncompleteListing(t *testing.T) {
	for _, data := range []string{`{}`, `{"galleries":[],"isLastPage":false}`, `{"galleries":[{"id":"1","fileName":"../a.jpg","size":10}],"isLastPage":true}`} {
		g := fakeGallery(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"code":0,"data":%s}`, data) })
		g.albums = []model.Album{{ID: "1"}}
		g.resources = map[string]model.Resource{}
		if _, _, err := g.ListAssets(t.Context(), ""); err == nil {
			t.Fatal("invalid page accepted")
		}
	}
}

func TestOriginal(t *testing.T) {
	for _, mode := range []string{"full", "resume", "bad-range", "foreign", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			g := fakeGallery(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Host == "i.mi.com" {
					if r.URL.Path != "/gallery/storage" || r.URL.Query().Get("id") != "9" {
						t.Fatal("bad locator")
					}
					fmt.Fprint(w, `{"code":0,"data":{"url":"https://a.mws.xiaomi.net/get"}}`)
					return
				}
				if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
					t.Fatal("forwarded credentials")
				}
				switch r.URL.Host {
				case "a.mws.xiaomi.net":
					host := "a.micloud.mi.com"
					if mode == "foreign" {
						host = "a.micloud.mi.com.example.org"
					}
					fmt.Fprintf(w, `callback({"url":"https://%s/file","meta":"example"})`, host)
				case "a.micloud.mi.com":
					w.Header().Set("Content-Type", "application/octet-stream")
					if r.Method != "POST" || r.PostFormValue("meta") != "example" {
						t.Fatal("expected read ticket")
					}
					if mode == "redirect" {
						http.Redirect(w, r, "https://example.org/file", 307)
						return
					}
					if mode == "full" {
						fmt.Fprint(w, "123456")
						return
					}
					if r.Header.Get("Range") != "bytes=3-5" {
						t.Fatal("bad offset")
					}
					if mode == "resume" {
						w.Header().Set("Content-Range", "bytes 3-5/6")
					} else {
						w.Header().Set("Content-Range", "bytes 0-2/6")
					}
					w.WriteHeader(206)
					fmt.Fprint(w, "456")
				default:
					t.Fatal("untrusted host reached")
				}
			})
			r := model.Resource{Locator: "1000/1/9", Role: model.RoleOriginal, Size: 6, SourceKey: g.key}
			offset := int64(3)
			if mode == "full" {
				offset = 0
			}
			body, err := g.OpenStream(t.Context(), r, offset)
			if mode != "resume" && mode != "full" {
				if err == nil {
					t.Fatal("invalid download accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			b, err := io.ReadAll(body)
			if err != nil || string(b) != "123456"[offset:] {
				t.Fatal("wrong file")
			}
		})
	}
}

func TestMetadataRange(t *testing.T) {
	g := fakeGallery(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host {
		case "i.mi.com":
			fmt.Fprint(w, `{"code":0,"data":{"url":"https://a.mws.xiaomi.net/get"}}`)
		case "a.mws.xiaomi.net":
			fmt.Fprint(w, `callback({"url":"https://a.micloud.mi.com/file","meta":"example"})`)
		case "a.micloud.mi.com":
			w.Header().Set("Content-Type", "application/octet-stream")
			if r.Header.Get("Range") != "bytes=0-131071" {
				t.Fatal("read entire photo")
			}
			w.Header().Set("Content-Range", "bytes 0-131071/250000")
			w.WriteHeader(206)
			fmt.Fprint(w, strings.Repeat("x", 131072))
		}
	})
	r := model.Resource{Locator: "1000/0/9", Name: "sample.jpg", Role: model.RoleOriginal, Size: 250000, SourceKey: g.key}
	got := g.ReadMetadataBatch(t.Context(), []model.Resource{r}, 1)
	if len(got) != 1 || got[0].Err != nil || got[0].EXIF != nil {
		t.Fatal("missing EXIF is a completed read")
	}
}
