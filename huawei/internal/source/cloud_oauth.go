package source

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
)

var oauthHost = regexp.MustCompile(`^oauth-login[0-9]*\.cloud\.huawei\.com$`)
var casHost = regexp.MustCompile(`^id[0-9]+\.cloud\.huawei\.com$`)

func securePortal(u *url.URL) bool {
	return u != nil && u.User == nil && u.Scheme == "https" && (u.Port() == "" || u.Port() == "443")
}

// Huawei's OAuth v3 pages submit their original query as a form. Keep the
// original encoding and order because the loginCallback includes signed fields.
func oauthStep(ctx context.Context, client *http.Client, page *url.URL, action string) (*url.URL, error) {
	if !securePortal(page) || !oauthHost.MatchString(page.Hostname()) {
		return nil, apperr.New(apperr.Login, "unexpected Huawei OAuth host")
	}
	origin := "https://" + page.Host
	params := url.Values{"reflushCode": {strconv.FormatFloat(rand.Float64(), 'f', -1, 64)}}
	for _, k := range []string{"display", "cVersion"} {
		if v := page.Query().Get(k); v != "" {
			params.Set(k, v)
		}
	}
	cp := *client
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req := cloud.Request{Client: &cp, Label: "Huawei OAuth", Method: http.MethodPost, URL: origin + "/oauth2/ajax/" + action, Query: params, Body: strings.NewReader(page.RawQuery),
		Header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "interfaceVersion": {"v3"}, "fromLoginAuth": {"false"}, "Origin": {origin}, "Referer": {page.String()}}}
	resp, err := req.Send(ctx)
	if err != nil {
		return nil, apperr.New(apperr.Login, "Huawei OAuth %s request failed", action)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, apperr.New(apperr.Login, "Huawei OAuth %s returned HTTP %d", action, resp.StatusCode)
	}
	var out struct {
		Success  json.RawMessage `json:"isSuccess"`
		Code     string          `json:"code"`
		Interact struct {
			CAS struct {
				Redirect string `json:"casLoginRedirectUrl"`
			} `json:"cas"`
		} `json:"loginInteractInfo"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out) != nil || trimJSON(out.Success) != "true" {
		return nil, apperr.New(apperr.Login, "Huawei OAuth %s did not authorize this session", action)
	}
	target := out.Code
	if action == "getLoginWay" && out.Interact.CAS.Redirect != "" {
		target = out.Interact.CAS.Redirect
	}
	if target == "" {
		return nil, apperr.New(apperr.Login, "Huawei OAuth %s requires additional interaction", action)
	}
	u, err := url.Parse(target)
	if err != nil || !securePortal(u) {
		return nil, apperr.New(apperr.Login, "invalid Huawei OAuth redirect")
	}
	if action == "getLoginWay" && casHost.MatchString(u.Hostname()) && u.Path == "/CAS/remoteLogin" {
		return u, nil
	}
	if u.Hostname() == "cloud.huawei.com" && u.Path == "/homeTransit" && u.Query().Get("code") != "" {
		return u, nil
	}
	return nil, apperr.New(apperr.Login, "unexpected Huawei OAuth destination")
}

func completeOAuth(ctx context.Context, client *http.Client, page *url.URL) error {
	for _, stage := range []string{"getLoginWay", "login"} {
		next, err := oauthStep(ctx, client, page, stage)
		if err != nil {
			return err
		}
		req := cloud.Request{Client: client, Label: "Huawei OAuth navigation", URL: next.String()}
		resp, err := req.Send(ctx)
		if err != nil {
			return apperr.New(apperr.Login, "Huawei OAuth navigation failed after %s", stage)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Request == nil {
			return apperr.New(apperr.Login, "Huawei OAuth navigation after %s returned HTTP %d", stage, resp.StatusCode)
		}
		page = resp.Request.URL
		if securePortal(page) && page.Hostname() == "cloud.huawei.com" && page.Path == "/home" {
			return initCloudHome(ctx, client)
		}
		if page.Path != "/oauth2/v3/loginCallback" || stage == "login" {
			return apperr.New(apperr.Login, "Huawei OAuth did not reach the cloud home page after %s", stage)
		}
	}
	return apperr.New(apperr.Login, "incomplete Huawei OAuth login")
}
