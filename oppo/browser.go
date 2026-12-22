// Package oppo reads HeyTap galleries using Go HTTP. Chrome is only used
// to authenticate in a dedicated profile, via a private pipe.
package oppo

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/chrome"
)

//go:embed page.js
var page string

const gallery = "https://cloud.oppo.com/module.html#/photo"

type Browser struct {
	*chrome.Browser
	account string
}

func openAt(ctx context.Context, dir string, interactive bool, url string) (*Browser, error) {
	return start(ctx, dir, interactive, url, nil)
}
func start(ctx context.Context, dir string, interactive bool, url string, qr *qrLogin) (*Browser, error) {
	profile := filepath.Join(dir, "oppo-browser")
	if !interactive {
		if _, err := os.Stat(filepath.Join(profile, "Default")); err != nil {
			return nil, errors.New("run 'auth login' with the same --profile first")
		}
	}
	proc, err := chrome.Open(ctx, profile, url, !interactive || (qr != nil && !qr.showBrowser))
	if err != nil {
		return nil, err
	}
	b := &Browser{Browser: proc}
	ok := false
	defer func() {
		if !ok {
			b.Close()
		}
	}()
	timeout := 35 * time.Second
	if qr != nil {
		timeout = 30 * time.Minute
	} else if interactive {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lastErr error
	var lastState string
	for {
		var account string
		err = b.evaluate(ctx, "ready", &account)
		if err != nil && ctx.Err() == nil {
			if os.Getenv("CLOUDPHOTOS_OPPO_DEBUG") == "1" {
				if state := err.Error(); state != lastState {
					fmt.Fprintln(os.Stderr, state)
					lastState = state
				}
			}
			lastErr = err
		}
		if err == nil && account != "" {
			b.account = account
			ok = true
			return b, nil
		}
		if qr != nil {
			if !qr.scannedAt.IsZero() && !qr.checked && time.Since(qr.scannedAt) > 10*time.Second {
				qr.checked = true
				fmt.Fprintln(os.Stderr, "OPPO: checking web gallery access...")
				// Keep the login tab alive for any additional confirmation.
				var probe struct{ TargetID string }
				if e := b.Call(ctx, "Target.createTarget", map[string]any{"url": gallery, "background": true}, &probe); e == nil {
					qr.probe = probe.TargetID
				}
			}
			if e := qr.step(ctx, b); e != nil {
				return nil, e
			}
		}
		// Login may open Photos in another tab. Follow only the gallery
		// in this process's dedicated browser profile.
		if interactive && ctx.Err() == nil {
			var tabs struct {
				TargetInfos []struct{ TargetID, URL, Type string }
			}
			if b.Call(ctx, "Target.getTargets", map[string]any{}, &tabs) == nil {
				for _, tab := range tabs.TargetInfos {
					if qr != nil && tab.TargetID == qr.probe && !qr.probeReady(ctx, b) {
						continue
					}
					if tab.Type != "page" || tab.TargetID == b.TargetID || !(strings.HasPrefix(tab.URL, "https://cloud.oppo.com/module.html#/photo") || strings.HasPrefix(tab.URL, "https://cloud.heytap.com/module.html#/photo")) {
						continue
					}
					var attached struct{ SessionID string }
					if b.Call(ctx, "Target.attachToTarget", map[string]any{"targetId": tab.TargetID, "flatten": true}, &attached) == nil {
						b.TargetID = tab.TargetID
						b.Session = attached.SessionID
						break
					}
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil, errors.New("Chrome exited; check for another open OPPO session")
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("OPPO gallery unavailable (%v); run 'auth login --browser' with the same --profile and open Photos in the login tab", lastErr)
		case <-time.After(time.Second):
		}
	}
}

func (b *Browser) evaluate(ctx context.Context, op string, dst any) error {
	arg, err := json.Marshal(map[string]any{"op": op, "account": b.account})
	if err != nil {
		return err
	}
	var result struct {
		ExceptionDetails *struct {
			LineNumber int
			Exception  struct{ Description string }
		}
		Result struct{ Value json.RawMessage }
	}
	err = b.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "(" + page + ")(" + string(arg) + ")", "awaitPromise": true, "returnByValue": true}, &result)
	if err != nil {
		return err
	}
	if e := result.ExceptionDetails; e != nil {
		for _, reason := range []string{"Failed to fetch", "is not a function", "Cannot read properties", "is not defined", "Illegal invocation", "NetworkError", "Invalid URL", "not a constructor"} {
			if strings.Contains(e.Exception.Description, reason) {
				return fmt.Errorf("OPPO %s: %s", op, reason)
			}
		}

		for _, msg := range []string{"gallery component unavailable", "account identity unavailable", "account changed", "read failed"} {
			if strings.HasPrefix(e.Exception.Description, "Error: "+msg) {
				return fmt.Errorf("OPPO %s: %s", op, msg)
			}
		}
		return fmt.Errorf("OPPO %s failed at web bridge line %d", op, e.LineNumber+1)
	}
	value := result.Result.Value
	if len(value) == 0 || string(value) == "null" {
		return fmt.Errorf("OPPO %s unavailable; check login and web app compatibility", op)
	}
	if op == "ready" && value[0] == '{' {
		var status struct{ Waiting string }
		if json.Unmarshal(value, &status) == nil {
			switch status.Waiting {
			case "network", "sign-in redirect", "outside Photos", "web app loading", "portal", "service notice":
				return fmt.Errorf("OPPO browser: %s", status.Waiting)
			}
		}
	}
	return json.Unmarshal(value, dst)
}
