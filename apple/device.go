package apple

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/portpowered/go-icloud/pkg/dependencies/bridge"
	"github.com/portpowered/go-icloud/pkg/dependencies/bridgewebsocket"
	models "github.com/portpowered/go-icloud/pkg/dependencymodels/bridge"
)

const authAgent = "cloudphotos/1.0"

func openAppleSocket(ctx context.Context, endpoint string) (bridge.Socket, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "wss" || u.User != nil || (u.Host != string(models.ProductionHost) && u.Host != string(models.SandboxHost)) {
		return nil, errors.New("untrusted Apple push endpoint")
	}
	return bridgewebsocket.Open(ctx, bridgewebsocket.Options{URL: endpoint, Origin: authBaseDefault, UserAgent: authAgent, Random: rand.Reader})
}

func (a *authClient) deviceOptions(appID string) bridge.Options {
	post := func(ctx context.Context, path string, body any) (int, error) {
		return a.doJSON(ctx, http.MethodPost, a.ep.authBase+"/appleauth/auth/bridge/"+path, body, func(h http.Header) {
			a.authHeaders(h)
			if appID != "" {
				h.Set("X-Apple-App-Id", appID)
			}
		}, nil)
	}
	return bridge.Options{
		Clock: time.Now, Entropy: rand.Reader, Timeout: 60 * time.Second, Open: a.openSocket,
		Exchange: func(ctx context.Context, step models.BridgeExchange) error {
			var payload any = step
			if step.NextStep == 0 {
				payload = map[string]string{"sessionUUID": step.SessionUUID, "ptkn": step.Ptkn}
			} else if raw, err := json.Marshal(step.Akdata); err == nil {
				// Apple's wire format embeds object-valued akdata as a JSON string.
				if string(raw) == "null" {
					step.Akdata = nil
				} else if raw[0] == '{' {
					step.Akdata = string(raw)
				}
				payload = step
			}
			status, err := post(ctx, "step/"+strconv.Itoa(int(step.NextStep)), payload)
			if err != nil {
				return err
			}
			if status != 200 && status != 204 && status != 409 {
				return fmt.Errorf("Apple device step %d rejected (HTTP %d)", step.NextStep, status)
			}
			return nil
		},
		Validate: func(ctx context.Context, id, code string) (bool, error) {
			status, err := post(ctx, "code/validate", map[string]string{"sessionUUID": id, "code": code})
			if err != nil {
				return false, err
			}
			switch status {
			case 200, 204, 409:
				return true, nil
			case 412:
				return false, nil
			}
			return false, fmt.Errorf("Apple device verification rejected (HTTP %d)", status)
		},
	}
}

func (a *authClient) startDevice(ctx context.Context) (*bridge.Session, error) {
	var page []byte
	status, err := a.doJSON(ctx, http.MethodGet, a.ep.authBase+"/appleauth/auth", nil, func(h http.Header) {
		a.authHeaders(h)
		h.Set("Accept", "text/html")
	}, &page)
	if err != nil {
		return nil, err
	}
	if status != 200 && status != 409 {
		return nil, fmt.Errorf("Apple verification page unavailable (HTTP %d)", status)
	}
	boot, err := bridge.ParseBootstrap(page)
	if err != nil || boot.TwoSV == nil || boot.TwoSV.BridgeInitiateData == nil {
		return nil, errors.New("Apple did not offer device push for this sign-in")
	}
	var appID string
	if id := boot.TwoSV.SourceAppId; id != nil {
		if s, e := id.AsBridgeBootstrapSecondFactorSourceAppId0(); e == nil {
			appID = s
		} else if n, e := id.AsBridgeBootstrapSecondFactorSourceAppId1(); e == nil {
			appID = strconv.Itoa(n)
		}
	}
	session, err := bridge.Start(ctx, *boot.TwoSV.BridgeInitiateData, a.deviceOptions(appID))
	if err != nil {
		return nil, errors.New("Apple device prompt failed or timed out")
	}
	push, err := session.Snapshot()
	if err != nil {
		session.Close()
		return nil, errors.New("invalid Apple device challenge")
	}
	if txn := push.Payload.Txnid; txn != nil && strings.HasSuffix(*txn, string(models.LegacyTransactionSuffix)) {
		session.Close()
		return nil, nil
	}
	return session, nil
}
