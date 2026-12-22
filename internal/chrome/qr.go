package chrome

import "context"

// QRCode decodes only the visible login square in memory, without
// requesting another ticket or saving the screenshot.
func (b *Browser) QRCode(ctx context.Context, x, y, width, height float64) (string, error) {
	if !(x >= 0 && y >= 0 && width >= 80 && height >= 80 && width <= 512 && height <= 512) {
		return "", nil
	}
	var shot struct{ Data string }
	if err := b.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png", "clip": map[string]any{"x": x, "y": y, "width": width, "height": height, "scale": 2}}, &shot); err != nil {
		return "", err
	}
	var qr struct{ Result struct{ Value string } }
	decode := `(async()=>{const img=new Image();img.src="data:image/png;base64,` + shot.Data + `";await img.decode();const codes=await new BarcodeDetector({formats:["qr_code"]}).detect(img);return codes[0]?.rawValue||""})()`
	if err := b.Call(ctx, "Runtime.evaluate", map[string]any{"expression": decode, "awaitPromise": true, "returnByValue": true}, &qr); err != nil {
		return "", err
	}
	return qr.Result.Value, nil
}
