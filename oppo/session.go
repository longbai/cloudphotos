package oppo

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var ErrLogin = errors.New("OPPO session unavailable or expired; run 'auth login' with the same --profile")

const sessionFile = "oppo-session.json"

// Session belongs to a single dedicated cloudphotos profile. API is the
// regional service selected by the signed-in OPPO website.
type session struct {
	Identity, Origin, API, Agent, Token string
	CToken                              json.Number
	Cookies                             []*http.Cookie
}

func (s *session) valid() bool {
	var id []json.RawMessage
	if json.Unmarshal([]byte(s.Identity), &id) != nil || len(id) != 3 || s.Token == "" || s.CToken == "" {
		return false
	}
	for _, domain := range []string{"oppo.com", "heytap.com"} {
		if s.Origin != "https://cloud."+domain {
			continue
		}
		for _, region := range []string{"cn", "sg", "in"} {
			if s.API == "https://ck-rest-"+region+"."+domain {
				return true
			}
		}
	}
	return false
}
func (s *session) key() string { return fmt.Sprintf("oppo-%x", sha256.Sum256([]byte(s.Identity))) }

func (b *Browser) handoff(ctx context.Context) (session, error) {
	var s session
	if err := b.evaluate(ctx, "session", &s); err != nil {
		return s, err
	}
	if !s.valid() || s.Identity != b.account {
		return s, errors.New("OPPO login returned an unsupported region or incomplete session")
	}
	var result struct {
		Cookies []*struct{ Name, Value, Path string }
	}
	if err := b.call(ctx, "Network.getCookies", map[string]any{"urls": []string{s.API + "/albumpc/v4/dayView", s.API + "/portal/h5/album/v1/getAlbumCount"}}, &result); err != nil {
		return s, err
	}
	for _, cookie := range result.Cookies {
		if cookie == nil || cookie.Name == "" || strings.ContainsAny(cookie.Name+cookie.Value, "\r\n;") {
			continue
		}
		s.Cookies = append(s.Cookies, &http.Cookie{Name: cookie.Name, Value: cookie.Value, Path: cookie.Path})
	}
	if len(s.Cookies) == 0 {
		return s, ErrLogin
	}
	return s, nil
}

func (s session) save(dir string) error {
	f, err := os.CreateTemp(dir, ".oppo-session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, sessionFile))
}
func load(dir string) (session, error) {
	var s session
	f, err := os.Open(filepath.Join(dir, sessionFile))
	if os.IsNotExist(err) {
		return s, ErrLogin
	}
	if err != nil {
		return s, err
	}
	defer f.Close()
	if json.NewDecoder(f).Decode(&s) != nil || !s.valid() || len(s.Cookies) == 0 {
		return s, ErrLogin
	}
	return s, nil
}
func Logout(dir string) error {
	if err := os.Remove(filepath.Join(dir, sessionFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.RemoveAll(filepath.Join(dir, "qr", "oppo-browser")); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(dir, "oppo-browser"))
}

// Login closes Chrome before making any gallery request in Go. The caller
// checks the profile binding before committing the new session with Save.
func Login(ctx context.Context, dir string, window bool, render func(string) error) (*Client, error) {
	var qr *qrLogin
	if !window {
		// Keep QR and manual sign-in separate. The same visible window
		// must stay available for the gallery permission prompt after scanning.
		dir = filepath.Join(dir, "qr")
		qr = &qrLogin{render: render, showBrowser: true}
	}
	b, err := start(ctx, dir, true, gallery, qr)
	if err != nil {
		return nil, err
	}
	s, err := b.handoff(ctx)
	b.Close()
	if err != nil {
		return nil, err
	}
	return verify(ctx, s)
}

func (c *Client) Save(dir string) error { return c.s.save(dir) }
