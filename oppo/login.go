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
	if err := b.call(ctx, "Page.getFrameTree", map[string]any{}, &frames); err != nil {
		return err
	}
	for _, child := range frames.FrameTree.ChildFrames {
		if !strings.HasPrefix(child.Frame.URL, "https://id.oppo.com/") && !strings.HasPrefix(child.Frame.URL, "https://id.heytap.com/") {
			continue
		}
		var world struct{ ExecutionContextID int }
		if err := b.call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": child.Frame.ID, "worldName": "cloudphotosLogin"}, &world); err != nil {
			return nil
		}
		params["contextId"] = world.ExecutionContextID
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
	if err := b.call(ctx, "Runtime.evaluate", params, &res); err != nil {
		return nil
	}
	v := res.Result.Value
	if v.Status != "" && q.status != v.Status {
		if os.Getenv("CLOUDPHOTOS_OPPO_DEBUG") == "1" {
			fmt.Fprintln(os.Stderr, "OPPO login stage", v.Status)
		}
		switch v.Status {
		case "failed":
			fmt.Fprintln(os.Stderr, "OPPO 登录页报告异常，请检查专用窗口")
		case "confirmed":
			if q.scannedAt.IsZero() {
				q.scannedAt = time.Now()
			}
			fmt.Fprintln(os.Stderr, "OPPO 已确认，正在等待相册授权")
		case "portal":
			if !q.scannedAt.IsZero() && q.showBrowser {
				fmt.Fprintln(os.Stderr, "若官网提示验证，请在专用窗口完成并进入相册")
			}
		case "unsupported":
			if q.showBrowser {
				return nil
			}
			return errors.New("Chrome QR detection unavailable; use auth login --browser")
		case "expired":
			fmt.Fprintln(os.Stderr, "OPPO 二维码过期，正在刷新…")
		case "scanned":
			q.scannedAt = time.Now()
			fmt.Fprintln(os.Stderr, "OPPO 已扫码，正在等待云服务网页完成授权…")
		case "agreement":
			fmt.Fprintln(os.Stderr, "OPPO 网页正在等待协议确认，请检查专用窗口")
		case "verification":
			fmt.Fprintln(os.Stderr, "OPPO 需要进一步验证")
		case "select QR":
			fmt.Fprintln(os.Stderr, "OPPO 正在获取扫码登录码")
		}
		q.status = v.Status
	}
	if q.shouldRefresh(v.Status, time.Now()) {
		q.shownAt, q.expiredAt = time.Time{}, time.Time{}
		fmt.Fprintln(os.Stderr, "OPPO 正在更新终端二维码…")
		return b.call(ctx, "Page.navigate", map[string]any{"url": gallery}, nil)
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
		err := b.call(ctx, "Runtime.evaluate", map[string]any{"expression": `[...document.querySelectorAll('iframe')].find(f => f.src.startsWith("https://id.oppo.com/")||f.src.startsWith("https://id.heytap.com/"))?.getBoundingClientRect().toJSON()`, "returnByValue": true}, &frame)
		if err != nil || frame.Result.Value == nil {
			return nil
		}
		v.X += frame.Result.Value.X
		v.Y += frame.Result.Value.Y
	}
	var shot struct{ Data string }
	if err := b.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png", "clip": map[string]any{"x": v.X, "y": v.Y, "width": v.Width, "height": v.Height, "scale": 2}}, &shot); err != nil {
		return err
	}
	var qr struct{ Result struct{ Value string } }
	decode := `(async()=>{const img=new Image();img.src="data:image/png;base64,` + shot.Data + `";await img.decode();const codes=await new BarcodeDetector({formats:["qr_code"]}).detect(img);return codes[0]?.rawValue||""})()`
	if err := b.call(ctx, "Runtime.evaluate", map[string]any{"expression": decode, "awaitPromise": true, "returnByValue": true}, &qr); err != nil {
		return err
	}
	payload := qr.Result.Value
	if payload == "" || payload == q.last {
		return nil
	}
	if q.last != "" {
		fmt.Fprintln(os.Stderr, "OPPO 二维码已更新，请扫描下方新码")
	}
	q.shownAt, q.expiredAt = time.Now(), time.Time{}
	q.scannedAt = time.Time{}
	q.checked = false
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
		if b.call(ctx, "Target.attachToTarget", map[string]any{"targetId": q.probe, "flatten": true}, &a) != nil {
			return false
		}
		q.probeSession = a.SessionID
	}
	old := b.session
	b.session = q.probeSession
	defer func() { b.session = old }()
	var ready struct{ Result struct{ Value bool } }
	return b.call(ctx, "Runtime.evaluate", map[string]any{"expression": `location.pathname==="/module.html" && !!document.querySelector("#photopagecont")`, "returnByValue": true}, &ready) == nil && ready.Result.Value
}
