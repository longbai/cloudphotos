// Package oppo reads HeyTap galleries using Go HTTP. Chrome is only used
// to authenticate in a dedicated profile, via a private pipe.
package oppo

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed page.js
var page string

const gallery = "https://cloud.oppo.com/module.html#/photo"

type Browser struct {
	cmd              *exec.Cmd
	in, out          *os.File
	reader           *bufio.Reader
	id               int
	session, account string
}

func executable() (string, error) {
	if runtime.GOOS == "windows" {
		return "", errors.New("OPPO browser login requires macOS or Linux")
	}
	if bin := os.Getenv("CLOUDPHOTOS_CHROME"); bin != "" {
		return exec.LookPath(bin)
	}
	for _, name := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium", "chromium-browser"} {
		if name != "" {
			if p, e := exec.LookPath(name); e == nil {
				return p, nil
			}
		}
	}
	return "", errors.New("install Chrome or set CLOUDPHOTOS_CHROME to the Chromium executable")
}

func openAt(ctx context.Context, dir string, interactive bool, url string) (*Browser, error) {
	return start(ctx, dir, interactive, url, nil)
}
func start(ctx context.Context, dir string, interactive bool, url string, qr *qrLogin) (*Browser, error) {
	bin, err := executable()
	if err != nil {
		return nil, err
	}
	profile := filepath.Join(dir, "oppo-browser")
	if !interactive {
		if _, err = os.Stat(filepath.Join(profile, "Default")); err != nil {
			return nil, errors.New("run 'auth login' with the same --profile first")
		}
	}
	if err = os.MkdirAll(profile, 0700); err != nil {
		return nil, err
	}
	b := &Browser{}
	ok := false
	defer func() {
		if !ok {
			b.Close()
		}
	}()
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	b.in = w
	defer r.Close()
	rr, ww, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	b.out = rr
	defer ww.Close()
	b.reader = bufio.NewReader(rr)
	args := []string{"--user-data-dir=" + profile, "--remote-debugging-pipe", "--window-size=1440,1000", "--lang=zh-CN", "--no-first-run", "--no-default-browser-check", "--restore-last-session", "--disable-sync", "--disable-background-mode", "about:blank"}
	if !interactive || (qr != nil && !qr.showBrowser) {
		args = append([]string{"--headless=new"}, args...)
	}
	b.cmd = exec.Command(bin, args...)
	b.cmd.ExtraFiles = []*os.File{r, ww}
	if err = b.cmd.Start(); err != nil {
		return nil, err
	}
	r.Close()
	ww.Close()
	var target struct{ TargetID string }
	if err = b.call(ctx, "Target.createTarget", map[string]any{"url": url}, &target); err != nil {
		return nil, err
	}
	var attached struct{ SessionID string }
	if err = b.call(ctx, "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil {
		return nil, err
	}
	b.session = attached.SessionID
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
				fmt.Fprintln(os.Stderr, "OPPO 正在检查网页相册访问权限…")
				// Keep the login tab alive for any additional confirmation.
				var probe struct{ TargetID string }
				if e := b.call(ctx, "Target.createTarget", map[string]any{"url": gallery, "background": true}, &probe); e == nil {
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
			if b.call(ctx, "Target.getTargets", map[string]any{}, &tabs) == nil {
				for _, tab := range tabs.TargetInfos {
					if qr != nil && tab.TargetID == qr.probe && !qr.probeReady(ctx, b) {
						continue
					}
					if tab.Type != "page" || tab.TargetID == target.TargetID || !(strings.HasPrefix(tab.URL, "https://cloud.oppo.com/module.html#/photo") || strings.HasPrefix(tab.URL, "https://cloud.heytap.com/module.html#/photo")) {
						continue
					}
					if b.call(ctx, "Target.attachToTarget", map[string]any{"targetId": tab.TargetID, "flatten": true}, &attached) == nil {
						target.TargetID = tab.TargetID
						b.session = attached.SessionID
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

func (b *Browser) Close() error {
	if b.cmd != nil && b.cmd.Process != nil {
		fmt.Fprintf(b.in, "{\"id\":%d,\"method\":\"Browser.close\"}\x00", b.id+1)
		timer := time.AfterFunc(5*time.Second, func() { b.cmd.Process.Kill() })
		b.cmd.Wait()
		timer.Stop()
	}
	if b.in != nil {
		b.in.Close()
	}
	if b.out != nil {
		b.out.Close()
	}
	return nil
}

type message struct {
	ID     int
	Result json.RawMessage
	Error  json.RawMessage
}

func (b *Browser) receive(ctx context.Context) (message, error) {
	var m message
	deadline, _ := ctx.Deadline()
	if err := b.out.SetReadDeadline(deadline); err != nil {
		return m, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { b.out.SetReadDeadline(time.Now()); close(done) })
	data, err := b.reader.ReadBytes(0)
	if !stop() {
		<-done
	}
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(data[:len(data)-1], &m)
}

func (b *Browser) call(ctx context.Context, method string, params any, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	b.id++
	req := map[string]any{"id": b.id, "method": method, "params": params}
	if method == "Runtime.evaluate" || strings.HasPrefix(method, "Page.") || strings.HasPrefix(method, "Network.") {
		req["sessionId"] = b.session
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err = b.in.Write(append(data, 0)); err != nil {
		return err
	}
	for {
		m, err := b.receive(ctx)
		if err != nil {
			return err
		}
		if m.ID != b.id {
			continue
		}
		if m.Error != nil {
			return fmt.Errorf("Chrome %s failed", method)
		}
		if dst == nil {
			return nil
		}
		return json.Unmarshal(m.Result, dst)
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
	err = b.call(ctx, "Runtime.evaluate", map[string]any{"expression": "(" + page + ")(" + string(arg) + ")", "awaitPromise": true, "returnByValue": true}, &result)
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
