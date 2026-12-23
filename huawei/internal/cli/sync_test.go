package cli_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/testdata"
)

func TestLoginIncrementalGPS(t *testing.T) {
	cfg := t.TempDir()
	const base = "https://cloud.huawei.test"
	generation, lists, checks := 1, 0, 0
	data := map[string][]byte{"p1": []byte("no EXIF"), "p2": testdata.CameraFixture(), "v": append(make([]byte, 300000), []byte("©xyz+30.2590+120.1390/")...)}
	var mu sync.Mutex
	probes := map[string]int{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/html/getHomeData":
			checks++
			fmt.Fprint(w, `{"code":0,"userId":"account1"}`)
		case "/album/queryAlbumInfo":
			fmt.Fprint(w, `{"code":0,"albumList":[{"albumId":"a","albumName":"test"}]}`)
		case "/album/galleryStatInfo":
			fmt.Fprintf(w, `{"code":0,"photoNum":%d,"videoNum":%d,"fversion":%d}`, generation, generation-1, generation)
		case "/album/getSimpleFile":
			lists++
			var req struct{ Type int }
			json.NewDecoder(r.Body).Decode(&req)
			ids := []string{"p1", "p2"}[:generation]
			if req.Type == 2 {
				ids = []string{"v"}
			}
			var rows []map[string]string
			for _, id := range ids {
				rows = append(rows, map[string]string{"uniqueId": id, "albumId": "a"})
			}
			send(map[string]any{"code": 0, "fileList": rows})
		case "/album/queryCloudFileName", "/album/getSingleUrl":
			var req struct{ FileList []struct{ UniqueId string } }
			json.NewDecoder(r.Body).Decode(&req)
			var rows []map[string]any
			for _, ref := range req.FileList {
				id := ref.UniqueId
				row := map[string]any{"uniqueId": id, "albumId": "a", "size": len(data[id]), "sha256": sha256Hex(data[id]), "fileName": id + ".jpg", "url": base + "/file/" + id}
				if id == "v" {
					row["fileName"] = "clip.mp4"
				}
				if id == "p2" {
					row["latitude"] = 31.2397
					row["longitude"] = 121.4998
				}
				rows = append(rows, row)
			}
			send(map[string]any{"code": 0, "fileList": rows, "urlList": rows})
		case "/proxyserver/driveFileProxy/preProcess":
			fmt.Fprint(w, `{"code":0}`)
		case "/file/p1", "/file/p2", "/file/v":
			mu.Lock()
			defer mu.Unlock()
			id := strings.TrimPrefix(r.URL.Path, "/file/")
			probes[id]++
			if id == "v" && probes[id] == 1 {
				w.WriteHeader(404)
				return
			}
			var start, end int
			if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || end-start >= 128<<10 || end >= len(data[id]) {
				t.Fatal("missing bounded Range")
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data[id])))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[id][start : end+1])
		default:
			t.Fatal("unexpected request", r.URL.Path)
		}
	})
	client := &http.Client{Transport: handlerTransport{h: handler}}
	login := func(wantCode int) string {
		before := checks
		out, stderr, code, err := runCLIWithHTTP(t, cfg, client, "auth", "login", "--base-url", base, "--cookie", "session=valid; CSRFToken=x", "--json")
		if checks-before != 1 {
			t.Fatalf("login and scan made %d session checks", checks-before)
		}
		if code != wantCode {
			t.Fatalf("login code %d, %v %s", code, err, stderr)
		}
		return out
	}
	if !strings.Contains(login(0), `"added": 1`) {
		t.Fatal("initial scan missing")
	}
	if !strings.Contains(login(0), `"added": 0`) || lists != 1 || probes["p1"] != 1 {
		t.Fatal("unchanged media fetched again")
	}
	generation = 2
	count, warnings, status, _ := runCLIWithHTTP(t, cfg, client, "query", "--count")
	if status != 0 || strings.TrimSpace(count) != "3" || !strings.Contains(warnings, "refresh incomplete") {
		t.Fatal(count, warnings, status)
	}
	out, _, code, err := runCLIWithHTTP(t, cfg, client, "query", "--count")
	if code != 0 || strings.TrimSpace(out) != "3" || probes["v"] != 3 {
		t.Fatalf("resume %v %s", err, out)
	}
	login(0)
	if lists != 3 || probes["p1"] != 1 || probes["v"] != 3 || probes["p2"] != 1 {
		t.Fatalf("unexpected calls %d %v", lists, probes)
	}
	out, _, code, err = runCLIWithHTTP(t, cfg, client, "query", "--details", "--json", "--id", "p2")
	if code != 0 || !strings.Contains(out, `"lens_model": "Prime"`) || !strings.Contains(out, `"camera_model": "Cam"`) {
		t.Fatal(err, out)
	}
	out, _, code, err = runCLIWithHTTP(t, cfg, client, "query", "--address", "West Lake", "--details", "--json")
	if code != 0 || !strings.Contains(out, `"address_zh": "西湖"`) || !strings.Contains(out, `"id": "v"`) {
		t.Fatalf("indexed cloud address: %v %s", err, out)
	}
	for place, id := range map[string]string{"西湖区": "v", "浦东新区": "p2"} {
		out, _, code, err := runCLIWithHTTP(t, cfg, client, "query", "--place", place, "--details", "--json")
		if code != 0 || !strings.Contains(out, `"id": "`+id+`"`) || !strings.Contains(out, `"latitude":`) {
			t.Fatalf("offline query failed %v %s", err, out)
		}
	}
}
