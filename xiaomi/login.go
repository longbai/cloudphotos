// Package xiaomi provides read-only Xiaomi Cloud album access and QR login.
package xiaomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	media "github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/qr"
)

const (
	account      = "https://account.xiaomi.com"
	cloud        = "https://i.mi.com"
	galleryURL   = cloud + "/gallery/"
	albumListURL = galleryURL + "user/album/list"
	qrPage       = account + "/fe/service/login/qrcode?_locale=zh_CN"
)

type session struct {
	UserID string `json:"userId"`
	Token  string `json:"serviceToken"`
}

type client struct{ http *http.Client }

func newClient(rt http.RoundTripper) *client {
	jar, _ := cookiejar.New(nil)
	return &client{&http.Client{Transport: rt, Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if !trusted(req.URL) || len(via) >= 6 {
			return errors.New("unexpected Xiaomi redirect")
		}
		req.Header.Del("Referer")
		return nil
	}}}
}

func trusted(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Port() == "" && (u.Host == "i.mi.com" || u.Host == "account.xiaomi.com" || strings.HasSuffix(u.Host, ".account.xiaomi.com"))
}

// Request URLs can contain one-time login secrets. Never return them in errors.
func (c *client) get(ctx context.Context, raw string, dst any) error {
	return c.query(ctx, raw, nil, dst)
}

func (c *client) query(ctx context.Context, raw string, params url.Values, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	referer := qrPage
	if u, err := url.Parse(raw); err == nil && u.Host == "i.mi.com" {
		referer = cloud + "/"
	}
	req := media.Request{Client: c.http, Label: "Xiaomi Cloud", URL: raw, Query: params, Trusted: trusted,
		Header: http.Header{"Referer": {referer}}}
	resp, err := req.Do(ctx)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if dst == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || json.Unmarshal(bytes.TrimPrefix(data, []byte("&&&START&&&")), dst) != nil {
		return errors.New("unable to parse Xiaomi Cloud response")
	}
	return nil
}

type challenge struct {
	LoginURL string
	QR       string
	LP       string
	Timeout  int
	Code     *int
}

func (c *client) issue(ctx context.Context) (challenge, error) {
	var params struct {
		QS, Callback, ServiceParam string
		Sign                       string `json:"_sign"`
	}
	var ch challenge
	// Start at Xiaomi Cloud so its signed return URL is bound to this login.
	var start struct{ Data struct{ LoginURL string } }
	loginParams := url.Values{"ts": {millis()}, "followUp": {cloud + "/"}, "_locale": {"zh_CN"}}
	if err := c.query(ctx, cloud+"/api/user/login", loginParams, &start); err != nil {
		return ch, err
	}
	entry, err := url.Parse(start.Data.LoginURL)
	if err != nil || !trusted(entry) || entry.Host != "account.xiaomi.com" || entry.Path != "/pass/serviceLogin" || entry.Query().Get("sid") != "i.mi.com" {
		return ch, errors.New("invalid Xiaomi Cloud sign-in entrypoint")
	}
	args := entry.Query()
	args.Set("_json", "true")
	entry.RawQuery = args.Encode()
	err = c.get(ctx, entry.String(), &params)
	if err != nil {
		return ch, err
	}
	if params.Sign == "" || params.QS == "" || !strings.HasPrefix(params.Callback, cloud+"/") {
		return ch, errors.New("missing Xiaomi Cloud sign-in parameters")
	}
	q := url.Values{"sid": {"i.mi.com"}, "_locale": {"zh_CN"}, "_qrsize": {"480"}, "_sign": {params.Sign}, "qs": {params.QS}, "callback": {params.Callback}, "serviceParam": {params.ServiceParam}, "needTheme": {"false"}, "showActiveX": {"false"}, "_dc": {millis()}}
	if err = c.query(ctx, account+"/longPolling/loginUrl", q, &ch); err != nil {
		return ch, err
	}
	if ch.Code == nil || *ch.Code != 0 || ch.Timeout <= 0 || ch.Timeout > 900 {
		return ch, errors.New("Xiaomi did not return a valid sign-in QR code")
	}
	for _, raw := range []string{ch.LoginURL, ch.LP} {
		u, err := url.Parse(raw)
		if err != nil || !trusted(u) || u.Host == "i.mi.com" {
			return ch, errors.New("invalid Xiaomi QR sign-in URL")
		}
	}
	return ch, nil
}

func millis() string { return strconv.FormatInt(time.Now().UnixMilli(), 10) }

func (c *client) login(ctx context.Context, out io.Writer) (session, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	for {
		ch, err := c.issue(ctx)
		if err != nil {
			return session{}, err
		}
		fmt.Fprintln(out, "Scan the QR code below with the Xiaomi phone Scanner app and confirm sign-in:")
		if err := qr.RenderQR(out, ch.LoginURL); err != nil {
			return session{}, err
		}
		wait, stop := context.WithTimeout(ctx, time.Duration(ch.Timeout)*time.Second)
		s, err := c.poll(wait, ch.LP)
		stop()
		if ctx.Err() != nil {
			return session{}, ctx.Err()
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			return s, err
		}
		fmt.Fprintln(out, "QR code expired; requesting a new QR code...")
	}
}

func (c *client) poll(ctx context.Context, lp string) (session, error) {
	for {
		var reply struct {
			Location        string
			UserID          json.Number
			Code            *int
			NotificationURL string
		}
		err := c.get(ctx, lp, &reply)
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return session{}, err
		}
		if reply.NotificationURL != "" {
			return session{}, errors.New("Xiaomi requires additional verification; complete verification in Xiaomi Account settings first")
		}
		if reply.Code != nil && *reply.Code != 0 {
			if *reply.Code == 70016 {
				// Long-poll keep-alive timeout; keep polling within the QR window.
				continue
			}
			if *reply.Code == 70008 {
				return session{}, context.DeadlineExceeded
			}
			return session{}, fmt.Errorf("Xiaomi QR sign-in incomplete (code %d)", *reply.Code)
		}
		if reply.Location != "" {
			if !strings.HasPrefix(reply.Location, cloud+"/") {
				return session{}, errors.New("invalid Xiaomi sign-in callback URL")
			}
			if reply.UserID != "" {
				origin, _ := url.Parse(cloud)
				c.http.Jar.SetCookies(origin, []*http.Cookie{{Name: "userId", Value: reply.UserID.String(), Path: "/", Secure: true}})
			}
			if err := c.get(ctx, reply.Location, nil); err != nil {
				return session{}, fmt.Errorf("Xiaomi Cloud authorization failed: %w", err)
			}
			s := session{UserID: reply.UserID.String()}
			u, _ := url.Parse(albumListURL)
			for _, cookie := range c.http.Jar.Cookies(u) {
				switch cookie.Name {
				case "serviceToken":
					s.Token = cookie.Value
				case "userId":
					if s.UserID != "" && s.UserID != cookie.Value {
						return session{}, errors.New("Xiaomi Cloud authorized account mismatch")
					}
					s.UserID = cookie.Value
				}
			}
			if !validID(s.UserID) || s.Token == "" {
				return session{}, errors.New("missing Xiaomi Cloud session credentials")
			}
			return s, nil
		}
		select {
		case <-ctx.Done():
			return session{}, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Check gallery access with only the credentials that will be persisted.
func (c *client) check(ctx context.Context, s session) error {
	u, _ := url.Parse(cloud)
	c.http.Jar.SetCookies(u, []*http.Cookie{{Name: "userId", Value: s.UserID, Path: "/", Secure: true}, {Name: "serviceToken", Value: s.Token, Path: "/", Secure: true}})
	var reply struct {
		Code *int
		Data struct{ Albums []json.RawMessage }
	}
	params := url.Values{"pageNum": {"0"}, "pageSize": {"1"}, "isShared": {"false"}, "numOfThumbnails": {"0"}, "ts": {millis()}}
	if err := c.query(ctx, albumListURL, params, &reply); err != nil {
		return err
	}
	if reply.Code == nil || *reply.Code != 0 || reply.Data.Albums == nil {
		return errors.New("Xiaomi Cloud gallery unauthorized or session expired; run 'xiaomi auth login'")
	}
	return nil
}
