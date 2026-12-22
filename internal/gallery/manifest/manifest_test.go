package manifest_test

import (
	"path/filepath"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/manifest"
)

func TestOpenEscapesSpecialPathCharacters(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "Photos #2?%20export")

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
