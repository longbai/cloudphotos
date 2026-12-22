package auth

import (
	"os"

	qrcode "github.com/skip2/go-qrcode"
)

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
