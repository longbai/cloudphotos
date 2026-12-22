package manifest_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/manifest"
)

func TestOpenEscapesSpecialPathCharacters(t *testing.T) {
	base := t.TempDir()
	name := "Photos #2?%20export"
	if runtime.GOOS == "windows" {
		name = "Photos #2&%20export"
	}
	dest := filepath.Join(base, name)

	m, err := manifest.Open(dest, true, false)
	if err != nil {
		t.Fatalf("Open(create): %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !manifest.Exists(dest) {
		t.Fatalf("expected manifest to exist at %s", manifest.Path(dest))
	}
	ro, err := manifest.Open(dest, false, true)
	if err != nil {
		t.Fatalf("Open(readOnly): %v", err)
	}
	if err := ro.Close(); err != nil {
		t.Fatalf("Close(readOnly): %v", err)
	}
}
