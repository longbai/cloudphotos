package oppo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChromeLoginBridge(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_CHROME") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_CHROME=1 for isolated Chrome integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/module.html":
			fmt.Fprint(w, `<!doctype html><script>
 window.globleVue = {fetchPhotoData(){},currentDevice:{modeType:"sync",deviceId:"syncAll"},
 getSignBridge: cb => cb()}
 window.webpackJsonp={push: entry => entry[1].cloudphotosRead(null,null,id=>({
 ff59:{a:{encryptPost: async url => ({code:200,data:{fileCount:{photo:1}}})}},
 "9ca4":{a:{photocount:"/count"}},
 "68d1":{l:k=>k,m:k=>123}
 })[id])}
 </script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	orig := page
	defer func() { page = orig }()
	page = strings.Replace(page, "https://cloud.oppo.com", server.URL, 1)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "oppo-browser", "Default"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	b, err := start(ctx, dir, false, server.URL+"/module.html", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var info session
	if err := b.evaluate(ctx, "session", &info); err != nil || info.Identity != b.account || info.Token != "TOKENKEY" || info.CToken.String() != "123" {
		t.Fatal("login bridge failed", err)
	}
}
