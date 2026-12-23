package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

func TestThumbFirst(t *testing.T) {
	cfg := t.TempDir()
	const base = "https://cloud.huawei.test"
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	var kinds []string

	var calls, preparations int
	client := &http.Client{Transport: handlerTransport{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "Mozilla/5.0 ") {
			t.Error("missing browser User-Agent")
		}
		switch r.URL.Path {
		case "/html/getHomeData":
			calls++
			fmt.Fprint(w, `{"code":0,"userid":"owner"}`)
		case "/album/queryAlbumInfo":
			fmt.Fprint(w, `{"code":0,"albumList":[{"albumId":"a","albumName":"Camera"}]}`)
		case "/album/galleryStatInfo":
			fmt.Fprint(w, `{"code":0,"photoNum":2,"videoNum":0,"fversion":1}`)
		case "/album/getSimpleFile":
			fmt.Fprint(w, `{"code":0,"fileList":[{"uniqueId":"a1","albumId":"a"},{"uniqueId":"a2","albumId":"a"}]}`)
		case "/proxyserver/driveFileProxy/preProcess":
			preparations++
			w.Header().Set("Set-Cookie", "prepared=yes; Path=/")
			fmt.Fprint(w, `{"code":0}`)
		case "/album/queryCloudFileName", "/album/getSingleUrl":
			var req struct {
				FileList []struct {
					UniqueID string
					FileName string
				}
				Type, ThumbType         string
				ThumbWidth, ThumbHeight int
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			rows := []map[string]any{}
			for _, ref := range req.FileList {
				id := ref.UniqueID
				rows = append(rows, map[string]any{"albumId": "a", "uniqueId": id, "fileName": id + ".heic", "size": 1200000, "sha256": sha256Hex([]byte(id)), "url": base + "/preview/" + id})
			}
			if r.URL.Path == "/album/queryCloudFileName" {
				json.NewEncoder(w).Encode(map[string]any{"code": 0, "fileList": rows})
				return
			}
			if req.Type != "1" && req.Type != "2" {

				json.NewEncoder(w).Encode(map[string]any{"code": 0, "urlList": rows})
				return
			}

			want := map[string]int{"1": 350, "2": 1920}[req.Type]
			if want == 0 || req.ThumbType != "imgszexqu" || req.ThumbWidth != want || req.ThumbHeight != want || req.FileList[0].FileName == "" {
				t.Error("unexpected preview request")
			}
			if req.Type == "2" && preparations != len(kinds) || req.Type == "1" && preparations != 0 {
				t.Error("unexpected preparation order")
			}
			kinds = append(kinds, req.Type)
			if len(rows) == 2 {
				rows[0], rows[1] = rows[1], rows[0]
			}
			w.Header().Set("CSRFToken", "new+token")
			w.Header().Set("Set-Cookie", "JSESSIONID=renewed; Path=/")
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "urlList": rows})
		case "/preview/a1", "/preview/a2":
			if r.Header.Get("Range") != "" {
				var start, end int
				fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/1200000", start, end))
				w.WriteHeader(http.StatusPartialContent)
				w.Write(make([]byte, end-start+1))
				return
			}
			if r.Header.Get("CSRFToken") != "new%2Btoken" {
				t.Error("missing updated CSRF token")
			}
			if len(kinds) == 2 {
				if _, err := r.Cookie("prepared"); err != nil {
					t.Error("missing preparation cookie")
				}
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if len(kinds) == 3 && preparations != 2 {
				t.Error("retry missing preparation")
			}
			w.Write(buf.Bytes())
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})}}
	run := func(args ...string) string {
		t.Helper()
		out, stderr, code, err := runCLIWithHTTP(t, cfg, client, args...)
		if code != 0 {
			t.Fatalf("%v %v %s", args, err, stderr)
		}
		return out
	}
	run("auth", "login", "--cookie", "session=ok", "--base-url", base)
	preparations = 0 // Count preview requests separately from the initial metadata scan.
	type page struct {
		Total int
		Items []struct {
			ID, Path string
			Cached   bool
		}
	}
	parse := func(out string) page {
		var p page
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	out, _, code, _ := runCLIWithHTTP(t, cfg, client, "thumb", "--local-only", "--json")
	if code != 4 || len(kinds) != 0 || !strings.Contains(out, "no cached preview") {
		t.Fatal(code, out, kinds)
	}
	p := parse(run("some", "--only-photos", "--json"))
	if p.Total != 2 || len(p.Items) != 2 || p.Items[0].Cached {
		t.Fatal("wrong first page")
	}
	for _, row := range p.Items {
		if filepath.Dir(row.Path) != filepath.Join(cfg, "thumbnail") {
			t.Fatal("thumbnail outside profile")
		}
		if f, err := os.Stat(row.Path); err != nil || (runtime.GOOS != "windows" && f.Mode().Perm() != 0600) {
			t.Fatal("bad preview cache")
		}
	}
	sess, err := auth.Load(cfg, "default")
	if err != nil || !strings.Contains(sess.Cookie, "JSESSIONID=renewed") || sess.CSRFToken != "new%2Btoken" {
		t.Fatal("renewal missing")
	}
	if _, _, code, _ := runCLIWithHTTP(t, cfg, client, "thumb", "--large"); code != 2 {
		t.Fatal("unscoped large preview allowed")
	}
	big := parse(run("thumb", "--large", "--id", p.Items[1].ID, "--json"))
	if len(big.Items) != 1 || big.Items[0].Path == p.Items[1].Path || strings.Join(kinds, ",") != "1,2,2" {
		t.Fatal("unexpected large preview")
	}
	if filepath.Dir(big.Items[0].Path) != filepath.Join(cfg, "cache", "large") {
		t.Fatal("large preview outside cache")
	}
	if err := auth.Delete(cfg, "default"); err != nil {
		t.Fatal(err)
	}
	before := calls
	cached := parse(run("thumb", "--offset", "1", "--limit", "1", "--json"))
	if len(cached.Items) != 1 || !cached.Items[0].Cached || cached.Items[0].Path != p.Items[1].Path || calls != before {
		t.Fatal("offline cache failed")
	}
	run("query", "--count")
	if calls != before {
		t.Fatal("query contacted cloud")
	}
}

func TestLoginReusesCookieAndRecoversOnce(t *testing.T) {
	cfg := t.TempDir()
	if err := auth.Save(cfg, "default", &auth.Session{AccountID: "owner", Cookie: "session=ok"}); err != nil {
		t.Fatal(err)
	}
	home, common := 0, 0
	unavailable := false
	client := &http.Client{Transport: handlerTransport{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html/getCommonParam":
			common++
			w.Header().Set("CSRFToken", "fresh")
			fmt.Fprint(w, `{"code":0}`)
		case "/html/getHomeData":
			home++
			if unavailable {
				w.WriteHeader(503)
				return
			}
			if home == 1 {
				w.WriteHeader(401)
				return
			}
			if r.Header.Get("CSRFToken") != "fresh" {
				t.Error("did not reuse renewed token")
			}
			fmt.Fprint(w, `{"code":0,"userid":"owner"}`)
		default:
			t.Errorf("unexpected QR or gallery endpoint %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})}}
	for range 2 {
		if _, _, code, err := runCLIWithHTTP(t, cfg, client, "auth", "login", "--skip-scan"); code != 0 {
			t.Fatal(err)
		}
	}
	if home != 3 || common != 1 {
		t.Fatalf("home=%d common=%d", home, common)
	}
	unavailable = true
	if _, _, code, _ := runCLIWithHTTP(t, cfg, client, "auth", "login", "--skip-scan"); code != 1 {
		t.Fatal("transient failure must not prompt login")
	}
}

func TestPreviewRejectedLinkStatus(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var links, preps int
			client := &http.Client{Transport: handlerTransport{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/html/getHomeData":
					fmt.Fprint(w, `{"code":0,"userid":"owner"}`)
				case "/album/queryCloudFileName":
					fmt.Fprint(w, `{"code":0,"fileList":[{"uniqueId":"id","albumId":"a","fileName":"f","size":1}]}`)
				case "/proxyserver/driveFileProxy/preProcess":
					preps++
					fmt.Fprint(w, `{"code":0}`)
				case "/album/getSingleUrl":
					links++
					fmt.Fprintf(w, `{"code":0,"urlList":[{"uniqueId":"id","url":"https://cloud.huawei.test/link?secret=%d"}]}`, links)
				case "/link":
					if r.URL.Query().Get("secret") != fmt.Sprint(links) {
						t.Error("stale URL")
					}
					w.WriteHeader(status)
				default:
					t.Error("unexpected endpoint")
					w.WriteHeader(500)
				}
			})}}
			c := source.NewCloud(auth.Session{BaseURL: "https://cloud.huawei.test", Cookie: "session=ok"}, client)
			defer c.Close()
			valid := model.Resource{SourceKey: c.Key(), Locator: "a|id", Size: 1}
			stale := valid
			stale.Size++
			res, err := c.Previews(t.Context(), []model.Resource{stale, valid, valid}, false)
			if err != nil || links != 2 || preps != 1 || len(res) != 3 || res[0].Err == nil || res[1].Err == nil || res[2].Err == nil {
				t.Fatalf("links=%d preparations=%d err=%v", links, preps, err)
			}
			msg := res[1].Err.Error()
			if !strings.Contains(res[0].Err.Error(), "changed") || res[2].Err.Error() != msg {
				t.Fatal("duplicate preview results lost their version-specific errors")
			}
			if !strings.Contains(msg, fmt.Sprintf("HTTP %d", status)) || strings.Contains(msg, "secret") {
				t.Error("missing HTTP status or exposed URL")
			}
		})
	}
}
