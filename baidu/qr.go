package baidu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/longbai/cloudphotos/internal/qr"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

const passport = "https://passport.baidu.com"

type passportLogin struct {
	client *http.Client
	gid    string
}

func newPassportLogin(transport http.RoundTripper) *passportLogin {
	jar, _ := cookiejar.New(nil)
	return &passportLogin{gid: strings.ToUpper(uuid.NewString()), client: &http.Client{Jar: jar, Transport: transport, Timeout: 75 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 6 || r.URL.Scheme != "https" || r.URL.User != nil || (r.URL.Host != "passport.baidu.com" && r.URL.Host != "pan.baidu.com") {
			return http.ErrUseLastResponse
		}
		r.Header.Set("Referer", home)
		return nil
	}}}
}

// Keep the one-time ticket and signed image URL out of diagnostics.
func (p *passportLogin) get(ctx context.Context, endpoint string, params url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, passport+endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("invalid Baidu sign-in request")
	}
	req.Header.Set("Referer", home)
	req.Header.Set("User-Agent", userAgent)
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Baidu sign-in request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Baidu sign-in request failed (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errors.New("failed to read Baidu sign-in response")
	}
	return data, nil
}

func (p *passportLogin) channel(ctx context.Context, path string, params url.Values, dst any) error {
	params.Set("gid", p.gid)
	params.Set("tpl", "netdisk")
	params.Set("apiver", "v3")
	params.Set("tt", strconv.FormatInt(time.Now().UnixMilli(), 10))
	data, err := p.get(ctx, path, params)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dst) != nil {
		return errors.New("invalid Baidu QR sign-in response")
	}
	return nil
}

func (p *passportLogin) show(ctx context.Context, out io.Writer) (string, error) {
	var meta struct {
		Errno        int
		Sign, ImgURL string
	}
	err := p.channel(ctx, "/v2/api/getqrcode", url.Values{"lp": {"pc"}, "qrloginfrom": {"pc"}}, &meta)
	if err != nil {
		return "", err
	}
	if meta.Errno != 0 || meta.Sign == "" {
		return "", fmt.Errorf("failed to obtain Baidu Netdisk QR code (errno=%d)", meta.Errno)
	}
	img, err := url.Parse("https://" + strings.TrimPrefix(strings.TrimPrefix(meta.ImgURL, "https:"), "//"))
	if err != nil || img.Host != "passport.baidu.com" || img.User != nil || img.Path != "/v2/api/qrcode" || img.Query().Get("sign") != meta.Sign {
		return "", errors.New("invalid Baidu Netdisk QR code URL")
	}
	data, err := p.get(ctx, img.Path, img.Query())
	if err != nil {
		return "", err
	}
	code, err := decodeQR(data)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(out, "Scan the QR code below with the Baidu Netdisk app and confirm on your phone:")
	return meta.Sign, qr.RenderQR(out, code)
}

func decodeQR(data []byte) (string, error) {
	invalid := errors.New("unable to decode Baidu Netdisk QR code")
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 1024 || cfg.Height > 1024 {
		return "", invalid
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return "", invalid
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return "", invalid
	}
	code, err := qrcode.NewQRCodeReader().DecodeWithoutHints(bitmap)
	if err != nil || code.GetText() == "" {
		return "", invalid
	}
	return code.GetText(), nil
}

// poll waits for a phone confirmation. A scan alone never authorizes a session.
func (p *passportLogin) poll(ctx context.Context, sign string) (ticket string, scanned bool, err error) {
	var reply struct {
		Errno   *int
		Channel json.RawMessage `json:"channel_v"`
	}
	if err := p.channel(ctx, "/channel/unicast", url.Values{"channel_id": {sign}, "callback": {""}}, &reply); err != nil {
		return "", false, err
	}
	if reply.Errno == nil {
		return "", false, errors.New("missing Baidu Netdisk QR status")
	}
	switch *reply.Errno {
	case 1:
		return "", false, nil
	case 0:
	default:
		return "", false, fmt.Errorf("QR sign-in channel unavailable; retry login (errno=%d)", *reply.Errno)
	}
	return confirmation(reply.Channel)
}

func confirmation(raw json.RawMessage) (string, bool, error) {
	var nested string
	if json.Unmarshal(raw, &nested) == nil {
		raw = []byte(nested)
	}
	var state struct {
		Status *int
		V      string
	}
	if json.Unmarshal(raw, &state) == nil && state.Status != nil {
		switch *state.Status {
		case 0:
			if state.V != "" {
				return state.V, true, nil
			}
		case 1:
			return "", true, nil
		case 2:
			return "", false, errors.New("sign-in canceled on phone")
		}
	}
	return "", false, errors.New("QR code invalid or expired; retry login")
}

func (p *passportLogin) login(ctx context.Context, log io.Writer) (session, error) {
	sign, err := p.show(ctx, log)
	if err != nil {
		return session{}, err
	}
	// Rotate only between completed long polls so a phone confirmation
	// already returned by the server takes priority over the timer.
	refreshAt := time.Now().Add(90 * time.Second)
	prompted := false
	for {
		ticket, scanned, err := p.poll(ctx, sign)
		if err != nil {
			return session{}, err
		}
		if ticket != "" {
			return p.finish(ctx, ticket)
		}
		if scanned && !prompted {
			fmt.Fprintln(log, "QR code scanned. Confirm sign-in on your phone...")
			prompted = true
		}
		if !prompted && !time.Now().Before(refreshAt) {
			fmt.Fprintln(log, "QR code expired, refreshed. Please scan the new QR code below:")
			sign, err = p.show(ctx, log)
			if err != nil {
				return session{}, err
			}
			refreshAt = time.Now().Add(90 * time.Second)
		}
		select {
		case <-ctx.Done():
			return session{}, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (p *passportLogin) finish(ctx context.Context, ticket string) (session, error) {
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	target := home + "disk/main"
	params := url.Values{"v": {now}, "bduss": {ticket}, "u": {target}, "loginVersion": {"v4"}, "qrcode": {"1"}, "tpl": {"netdisk"}, "apiver": {"v3"}, "tt": {now}, "traceid": {""}, "callback": {""}}
	if _, err := p.get(ctx, "/v3/login/main/qrbdusslogin", params); err != nil {
		return session{}, err
	}
	auth := url.Values{"return_type": {"5"}, "tpl": {"netdisk"}, "u": {target}}
	if _, err := p.get(ctx, "/v3/login/api/auth/", auth); err != nil {
		return session{}, err
	}
	s := session{Cookies: map[string]string{}}
	for _, endpoint := range []string{pcs + "file", home + "api/gettemplatevariable"} {
		u, _ := url.Parse(endpoint)
		for _, cookie := range p.client.Jar.Cookies(u) {
			s.addCookie(cookie.Name, cookie.Value)
		}
	}
	if s.Cookies["BDUSS"] == "" && s.Cookies["BDUSS_BFESS"] == "" {
		return session{}, errors.New("Baidu Netdisk authorization incomplete; run 'auth login --browser' to finish web verification")
	}
	return s, nil
}
