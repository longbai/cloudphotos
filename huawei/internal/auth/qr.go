package auth

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	qrcode "github.com/skip2/go-qrcode"
)

// RenderQR writes a compact UTF-8 half-block QR code for content to w.
// Light modules are rendered as filled blocks so the quiet zone and code scan
// reliably on dark terminal backgrounds as well as light ones.
func RenderQR(w io.Writer, content string) error {
	q, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return fmt.Errorf("encode qr code: %w", err)
	}
	q.DisableBorder = false
	bm := q.Bitmap()
	if len(bm) == 0 {
		return fmt.Errorf("empty qr bitmap")
	}

	// Pin foreground and background on terminals, including light themes.
	file, ok := w.(*os.File)
	color := ok && isatty.IsTerminal(file.Fd()) && os.Getenv("TERM") != "dumb"
	var b strings.Builder
	for y := 0; y < len(bm); y += 2 {
		if color {
			b.WriteString("\x1b[97;40m")
		}
		for x := 0; x < len(bm[y]); x++ {
			topLight := !bm[y][x]
			botLight := true
			if y+1 < len(bm) {
				botLight = !bm[y+1][x]
			}
			switch {
			case topLight && botLight:
				b.WriteRune('█')
			case topLight && !botLight:
				b.WriteRune('▀')
			case !topLight && botLight:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		if color {
			b.WriteString("\x1b[0m")
		}
		b.WriteByte('\n')
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// TempQRPNG creates a private image for terminals too narrow to render the code.
// The caller removes it on refresh or exit.
func TempQRPNG(dir, content string) (string, error) {
	data, err := qrcode.Encode(content, qrcode.Medium, 512)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "huawei-*.png")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
