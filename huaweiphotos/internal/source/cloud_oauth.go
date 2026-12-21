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

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/oauth2/ajax/"+action+"?"+params.Encode(), strings.NewReader(page.RawQuery))
	if err != nil {
		return nil, apperr.New(apperr.Login, "invalid OAuth request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("interfaceVersion", "v3")
	req.Header.Set("fromLoginAuth", "false")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", page.String())
	cp := *client
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cp.Do(req)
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
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next.String(), nil)
		if err != nil {
			return apperr.New(apperr.Login, "invalid Huawei OAuth navigation")
		}
		resp, err := client.Do(req)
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
