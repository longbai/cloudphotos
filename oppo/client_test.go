package oppo

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGoSession(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_OPPO_SESSION") != "1" {
		t.Skip("live profile")
	}
	home, _ := os.UserHomeDir()
	t.Setenv("CLOUDPHOTOS_CHROME", filepath.Join(t.TempDir(), "missing"))
	c, err := Open(t.Context(), filepath.Join(home, ".cloudphotos", "oppo"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, _, err := c.mediaAuth(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func exampleSession() session {
	return session{Identity: `["account","sync","syncAll"]`, Origin: "https://cloud.oppo.com", API: "https://ck-rest-cn.oppo.com", Agent: "test", Token: "example", CToken: json.Number("120"),
		Cookies: []*http.Cookie{{Name: "test", Value: "private", Path: "/"}}}
}

func TestPrivateSession(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLOUDPHOTOS_CHROME", filepath.Join(dir, "missing"))
	if _, err := Open(t.Context(), dir); !errors.Is(err, ErrLogin) {
		t.Fatal("expected login prompt without browser", err)
	}
	s := exampleSession()
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "session.json"))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		t.Fatal("session permissions", err)
	}
	copy, err := load(dir)
	if err != nil || copy.key() != s.key() {
		t.Fatal("session mismatch", err)
	}
	s.API = "https://ck-rest-cn.oppo.com.invalid"
	if s.valid() {
		t.Fatal("untrusted endpoint")
	}
	if err = Logout(dir); err != nil {
		t.Fatal(err)
	}
	if _, err = load(dir); !errors.Is(err, ErrLogin) {
		t.Fatal(err)
	}
}

func TestGoGallery(t *testing.T) {
	c := newClient(exampleSession())
	defer c.Close()
	signs := 0
	c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: 200, Header: make(http.Header), Request: r}
		var data string
		if r.URL.Host == "cdn.example" {
			if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Origin") != "" {
				t.Fatal("credentials leaked to CDN")
			}
			data = "media"
			resp.ContentLength = 5
			if r.Header.Get("Range") == "bytes=1-3" {
				resp.StatusCode = 206
				resp.Header.Set("Content-Range", "bytes 1-3/5")
				data = "edi"
				resp.ContentLength = 3
			}
		} else {
			if r.URL.Host != "ck-rest-cn.oppo.com" || r.Header.Get("Cookie") != "test=private" {
				t.Fatal("bad origin or missing session")
			}
			switch r.URL.Path {
			case photosPath:
				body, _ := io.ReadAll(r.Body)
				if r.Method != "POST" || r.Header.Get("OCLOUD-DIGITAL-ENVELOPE") != "V2" || len(strings.Split(string(body), ".")) != 3 {
					t.Fatal("invalid envelope")
				}
				data = `{"code":200,"data":{"items":[{"date":"2025-01-01","cloudAlbumItemList":[{"globalUniqId":9007199254740993,"oosId":"file","fileMediaType":"1","fileName":"photo.jpg","fileSize":5}]}],"final":false,"transparent":"next"}}`
			case albumsPath:
				data = `{"code":200,"data":{"albumContents":[{"albumType":1,"albumId":99,"albumName":"Trip"}],"hasMore":false}}`
			case membersPath:
				data = `{"code":200,"data":{"items":[{"albumH5ItemList":[{"globalUniqId":"a"}]}],"hasMore":false}}`
			case "/albumpc/v1/sign":
				signs++
				data = `{"errorCode":0,"token":"ticket"}`
			case "/albumpc/v1/getRoute":
				data = `{"errorCode":0,"route":{"bucket":"storage"}}`
			case "/albumpc/v2/getThumbnail", "/albumpc/v4/download_file":
				if r.Method != "GET" || r.URL.Query().Get("sign") != "ticket" {
					t.Fatal("invalid download")
				}
				resp.StatusCode = 302
				resp.Header.Set("Location", "https://cdn.example/media")
			default:
				t.Fatal("unexpected endpoint", r.URL.Path)
			}
		}
		resp.Body = io.NopCloser(strings.NewReader(data))
		return resp, nil
	})
	ctx := t.Context()
	albums, err := c.List(ctx, "albums", "", "")
	if err != nil || len(albums.Albums) != 1 || albums.Albums[0].ID != "99" {
		t.Fatal(err)
	}
	members, err := c.List(ctx, "members", "", "99")
	if err != nil || len(members.Items) != 1 || members.Items[0].ID != "a" {
		t.Fatal(err)
	}
	p, err := c.List(ctx, "photos", "", "")
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != "9007199254740993" || p.Next != "next" || !*p.More {
		t.Fatal(err)
	}
	ref := p.Items[0].Ref
	if b, size, err := c.ReadRange(ctx, ref, 1, 3); err != nil || size != 5 || string(b) != "edi" {
		t.Fatal(err, size, string(b))
	}
	if b, _, err := c.ReadRange(ctx, ref, 0, 2); err != nil || string(b) != "me" {
		t.Fatal(err, string(b))
	}
	if _, _, err := c.ReadRange(ctx, ref, 2, 2); err == nil {
		t.Fatal("ignored range")
	}
	preview, err := c.Preview(ctx, ref, false)
	if err != nil || string(preview) != "media" {
		t.Fatal(err)
	}
	stream, err := c.Download(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil || string(data) != "media" || signs != 1 {
		t.Fatal(err, signs)
	}
}
