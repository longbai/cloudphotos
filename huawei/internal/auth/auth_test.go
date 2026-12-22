package auth

import (
	"image/png"
	"os"
	"runtime"
	"testing"
	"unicode/utf8"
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
	if info, err := f.Stat(); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		t.Fatal("QR file is not private")
	}
	if _, err := png.Decode(f); err != nil {
		t.Fatal(err)
	}
}

func TestMaskAccountUTF8(t *testing.T) {
	cases := []string{"张三丰李四", "用户", "张三丰@example.com", "ab@c.com", "13800138000"}
	for _, in := range cases {
		got := MaskAccount(in)
		if !utf8.ValidString(got) {
			t.Fatalf("MaskAccount(%q) returned invalid UTF-8: %q", in, got)
		}
	}
}
