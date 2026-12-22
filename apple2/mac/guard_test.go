package mac

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLibraryIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("lsof output uses POSIX paths")
	}
	database := func() string {
		dir := filepath.Join(t.TempDir(), "album photos.photoslibrary", "database")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "Photos.sqlite")
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	a, b := database(), database()
	if err := checkOpen(a, "p1\nn"+a+"\n"); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"", "n" + b, "n" + a + "\nn" + b, "n" + a + "-wal"} {
		if checkOpen(a, data) == nil {
			t.Fatal(data)
		}
	}
}
func TestReferenceBoundary(t *testing.T) {
	root := t.TempDir()
	dest := t.TempDir()
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(real, "x.jpg")
	if err := os.WriteFile(f, []byte("jpg"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := stageReference(root, f, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := stageReference(dest, f, root); err == nil {
		t.Fatal("accepted outside root")
	}
}

func TestRejectUnsupportedActions(t *testing.T) {
	for _, action := range []string{"create", "import", "edit", "batch-edit", "unknown"} {
		if _, err := Apply(Request{Action: action}); err == nil || err.Error() != "unsupported Photos operation" {
			t.Errorf("%s: %v", action, err)
		}
	}
}
