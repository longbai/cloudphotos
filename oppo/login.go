package oppo

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

//go:embed login.js
var loginScript string

type qrLogin struct {
	showBrowser, checked bool
	scannedAt            time.Time
	probe, probeSession  string
	frameID              string
	frameContextID       int
	render               func(string) error
	last                 string
	status               string
	missingSince         time.Time
	shownAt, expiredAt   time.Time
}

// Prefer the official refresh control. Some versions leave the expired
// square on screen, so reopen the login flow if it fails to issue a new code.
func (q *qrLogin) shouldRefresh(status string, now time.Time) bool {
	switch status {
	case "expired":
		if q.expiredAt.IsZero() {
			q.expiredAt = now
		}
		return now.Sub(q.expiredAt) >= 6*time.Second
	case "QR visible":
		if !q.expiredAt.IsZero() {
			return now.Sub(q.expiredAt) >= 8*time.Second
		}
		return !q.shownAt.IsZero() && now.Sub(q.shownAt) >= 90*time.Second
	case "scanned", "verification", "agreement", "confirmed":
		q.shownAt, q.expiredAt = time.Time{}, time.Time{}
	}
	return false
}

func (q *qrLogin) step(ctx context.Context, b *Browser) error {
	params := map[string]any{"expression": loginScript, "awaitPromise": true, "returnByValue": true, "userGesture": true}
	var frames struct {
		FrameTree struct {
			ChildFrames []struct{ Frame struct{ ID, URL string } }
		}
	}
	if err := b.Call(ctx, "Page.getFrameTree", map[string]any{}, &frames); err != nil {
		return err
	}
	for _, child := range frames.FrameTree.ChildFrames {
		if !strings.HasPrefix(child.Frame.URL, "https://id.oppo.com/") && !strings.HasPrefix(child.Frame.URL, "https://id.heytap.com/") {
			continue
		}
		if q.frameID != child.Frame.ID || q.frameContextID == 0 {
			var world struct{ ExecutionContextID int }
			if err := b.Call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": child.Frame.ID, "worldName": "cloudphotosLogin"}, &world); err != nil {
				return nil
			}
			q.frameID = child.Frame.ID
			q.frameContextID = world.ExecutionContextID
		}
		params["contextId"] = q.frameContextID
		break
	}
	var res struct {
		Result struct {
			Value struct {
				X, Y, Width, Height float64
				Unavailable         bool
				Status              string
			}
		}
	}
	if err := b.Call(ctx, "Runtime.evaluate", params, &res); err != nil {
		q.frameID, q.frameContextID = "", 0
		return nil
	}
	v := res.Result.Value
	if v.Status != "" && q.status != v.Status {
		if os.Getenv("CLOUDPHOTOS_OPPO_DEBUG") == "1" {
			fmt.Fprintln(os.Stderr, "OPPO login stage", v.Status)
		}
		switch v.Status {
		case "failed":
			fmt.Fprintln(os.Stderr, "OPPO sign-in page reported an error; check the dedicated Chrome window.")
		case "confirmed":
			if q.scannedAt.IsZero() {
				q.scannedAt = time.Now()
			}
			fmt.Fprintln(os.Stderr, "OPPO sign-in confirmed; waiting for Photos authorization...")
		case "portal":
			if !q.scannedAt.IsZero() && q.showBrowser {
				fmt.Fprintln(os.Stderr, "Complete any portal verification in the dedicated Chrome window and open Photos.")
			}
		case "unsupported":
			if q.showBrowser {
				return nil
			}
			return errors.New("Chrome QR detection unavailable; use auth login --browser")
		case "expired":
			fmt.Fprintln(os.Stderr, "OPPO QR code expired; refreshing...")
		case "scanned":
			q.scannedAt = time.Now()
			fmt.Fprintln(os.Stderr, "OPPO QR code scanned; waiting for web authorization...")
		case "agreement":
			fmt.Fprintln(os.Stderr, "OPPO web page is waiting for terms confirmation; check the dedicated Chrome window.")
		case "verification":
			fmt.Fprintln(os.Stderr, "OPPO requires additional verification.")
		case "select QR":
			fmt.Fprintln(os.Stderr, "OPPO: requesting QR sign-in code...")
		}
		q.status = v.Status
	}
	if q.shouldRefresh(v.Status, time.Now()) {
		q.shownAt, q.expiredAt = time.Time{}, time.Time{}
		fmt.Fprintln(os.Stderr, "OPPO: refreshing terminal QR code...")
		return b.Call(ctx, "Page.navigate", map[string]any{"url": gallery}, nil)
	}
	if v.Unavailable && !q.showBrowser {
		if q.missingSince.IsZero() {
			q.missingSince = time.Now()
		}
		if time.Since(q.missingSince) > 12*time.Second {
			return errors.New("OPPO did not offer QR sign-in for this session; use auth login --browser")
		}
	} else {
		q.missingSince = time.Time{}
	}
	if v.Width < 100 || v.Height < 100 || v.Width > 512 || v.Height > 512 {
		return nil
	}
	// Read only the visible QR square in memory. Never request a second
	// ticket or write the code to a file.
	if params["contextId"] != nil {
		var frame struct {
			Result struct{ Value *struct{ X, Y float64 } }
		}
		err := b.Call(ctx, "Runtime.evaluate", map[string]any{"expression": `[...document.querySelectorAll('iframe')].find(f => f.src.startsWith("https://id.oppo.com/")||f.src.startsWith("https://id.heytap.com/"))?.getBoundingClientRect().toJSON()`, "returnByValue": true}, &frame)
		if err != nil || frame.Result.Value == nil {
			return nil
		}
		v.X += frame.Result.Value.X
		v.Y += frame.Result.Value.Y
	}
	payload, err := b.QRCode(ctx, v.X, v.Y, v.Width, v.Height)
	if err != nil {
		return err
	}
	if payload == "" || payload == q.last {
		return nil
	}
	if q.last != "" {
		fmt.Fprintln(os.Stderr, "OPPO QR code updated; scan the new QR code below:")
	}
	q.shownAt, q.expiredAt = time.Now(), time.Time{}
	q.scannedAt = time.Time{}
	q.checked = false
	if q.probe != "" {
		_ = b.Call(ctx, "Target.closeTarget", map[string]any{"targetId": q.probe}, nil)
	}
	q.probe, q.probeSession = "", ""
	q.last = payload
	return q.render(payload)
}

func LoginQR(ctx context.Context, dir string, render func(string) error) (*Browser, error) {
	return start(ctx, dir, true, gallery, &qrLogin{render: render})
}

// probeReady checks the official Photos page without leaving an outstanding
// verification prompt or switching to a tab that redirects back to sign-in.
func (q *qrLogin) probeReady(ctx context.Context, b *Browser) bool {
	if q.probeSession == "" {
		var a struct{ SessionID string }
		if b.Call(ctx, "Target.attachToTarget", map[string]any{"targetId": q.probe, "flatten": true}, &a) != nil {
			return false
		}
		q.probeSession = a.SessionID
	}
	old := b.Session
	b.Session = q.probeSession
	defer func() { b.Session = old }()
	var ready struct{ Result struct{ Value bool } }
	return b.Call(ctx, "Runtime.evaluate", map[string]any{"expression": `location.pathname==="/module.html" && !!document.querySelector("#photopagecont")`, "returnByValue": true}, &ready) == nil && ready.Result.Value
}
