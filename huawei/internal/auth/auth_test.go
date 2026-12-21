package auth

import (
	"image/png"
	"os"
	"testing"
)

func TestPrivateQRPNG(t *testing.T) {
	path, err := TempQRPNG(t.TempDir(), "https://example.org/test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("QR file is not private")
	}
	if _, err := png.Decode(f); err != nil {
		t.Fatal(err)
	}
}
