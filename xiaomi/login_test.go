package xiaomi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLoginAndStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, ".cloudphotos", "xiaomi", "profiles", "work", "session.json")
	user := "123"
	approved := true
	checked := 0
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.Path {
		case "/api/user/login":
			fmt.Fprint(w, `{"data":{"loginUrl":"https://account.xiaomi.com/pass/serviceLogin?sid=i.mi.com&callback=example"}}`)
		case "/pass/serviceLogin":
			if r.URL.Query().Get("callback") != "example" {
				t.Error("lost cloud callback")
			}
			fmt.Fprint(w, `&&&START&&&{"qs":"query","_sign":"mock-sign","callback":"https://i.mi.com/sts?sign=test"}`)
		case "/longPolling/loginUrl":
			if r.URL.Query().Get("callback") != "https://i.mi.com/sts?sign=test" {
				t.Error("unexpected callback")
			}
			fmt.Fprint(w, `{"code":0,"timeout":300,"loginUrl":"https://c3.account.xiaomi.com/mock","lp":"https://c3.lp.account.xiaomi.com/poll"}`)
		case "/poll":
			fmt.Fprintf(w, `{"code":0,"userId":"%s","location":"https://i.mi.com/sts"}`, user)
		case "/sts":
			http.SetCookie(w, &http.Cookie{Name: "serviceToken", Value: "mock-token", Path: "/", Secure: true})
			fmt.Fprint(w, "ok")
		case "/gallery/user/album/list":
			checked++
			id, e := r.Cookie("userId")
			token, te := r.Cookie("serviceToken")
			if e != nil || te != nil || token.Value != "mock-token" || id.Value != user {
				t.Fatal("missing gallery session")
			}
			if approved {
				fmt.Fprint(w, `{"code":0,"data":{"albums":[]}}`)
			} else {
				fmt.Fprint(w, `{"code":401}`)
			}
		default:
			t.Fatal("unexpected network request")
		}
		return w.Result(), nil
	})
	run := func(op string, want int) {
		t.Helper()
		var out, log bytes.Buffer
		cmd := command(&out, &log, rt)
		cmd.SetOut(&out)
		cmd.SetErr(&log)
		args := []string{"auth", op, "--profile", "work", "--json"}
		if op == "login" {
			args = append(args, "--skip-scan")
		}
		cmd.SetArgs(args)
		err := cmd.Execute()
		if apperr.Code(err) != want {
			t.Fatalf("%s: %v", op, err)
		}
		if strings.Contains(out.String()+log.String(), "mock-token") {
			t.Fatal("token disclosed")
		}
	}
	run("status", apperr.Login)
	run("login", 0)
	st, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatal("invalid session permissions")
	}
	run("status", 0)
	user = "456"
	run("login", apperr.Mismatch)
	user = "123"
	run("status", 0)
	if checked != 3 {
		t.Fatal("gallery not checked")
	}
	run("logout", 0)
	approved = false
	run("login", apperr.Login)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("saved before gallery confirmation")
	}
}

func TestLoginRequestSafety(t *testing.T) {
	c := newClient(roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "i.mi.com" {
			t.Fatal("unexpected redirect")
		}
		return nil, errors.New("private")
	}))
	for _, raw := range []string{"http://i.mi.com", "https://i.mi.com.example.invalid", "https://user@i.mi.com", "https://account.xiaomi.com.invalid"} {
		if c.get(t.Context(), raw, nil) == nil {
			t.Fatal("unsafe address")
		}
	}
	if err := c.get(t.Context(), cloud+"/sts?ticket=private", nil); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("error exposed ticket")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.login(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel ignored")
	}
}
