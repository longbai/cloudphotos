// Package chrome owns an isolated Chrome process for interactive login only.
package chrome

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type Browser struct {
	cmd      *exec.Cmd
	in, out  *os.File
	reader   *bufio.Reader
	id       int
	Session  string
	TargetID string
}

func executable() (string, error) {
	if runtime.GOOS == "windows" {
		return "", errors.New("Chrome login requires macOS or Linux")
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

func Open(ctx context.Context, profile, url string, headless bool) (*Browser, error) {
	bin, err := executable()
	if err != nil {
		return nil, err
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
	if headless {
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
	if err = b.Call(ctx, "Target.createTarget", map[string]any{"url": url}, &target); err != nil {
		return nil, err
	}
	var attached struct{ SessionID string }
	if err = b.Call(ctx, "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil {
		return nil, err
	}
	b.Session = attached.SessionID
	b.TargetID = target.TargetID
	ok = true
	return b, nil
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

func (b *Browser) Call(ctx context.Context, method string, params any, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	b.id++
	req := map[string]any{"id": b.id, "method": method, "params": params}
	if method == "Runtime.evaluate" || strings.HasPrefix(method, "Page.") || strings.HasPrefix(method, "Network.") {
		req["sessionId"] = b.Session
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
