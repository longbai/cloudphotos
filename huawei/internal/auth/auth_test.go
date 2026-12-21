package auth

import (
	"image/png"
	"os"
	"testing"
)

func TestRemoveMatchingHomeCookie(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, err := SaveHomeCookie("default", "session=mine")
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveMatchingHomeCookie("default", "session=other"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := RemoveMatchingHomeCookie("default", "session=mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cookie still exists")
	}
}

func TestPrivateQRPNG(t *testing.T) {
	path, err := TempQRPNG("https://example.org/test")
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
