package exporter

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/apple2/photos"
)

func TestFinderAttributes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "照片 test.jpg")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	asset := photos.Asset{Keywords: []string{"上海", "A & B"}, Title: "Day 1: A/B"}
	opts := Options{Processing: Processing{FinderTags: true, Xattrs: []string{"com.longbai.test={title}"}}}
	if err := opts.after(file, asset); err != nil {
		t.Fatal(err)
	}
	read := func(key string) []byte {
		data, err := exec.Command("/usr/bin/xattr", "-px", key, file).Output()
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := hex.DecodeString(strings.Join(strings.Fields(string(data)), ""))
		if err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	cmd := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	cmd.Stdin = bytes.NewReader(read("com.apple.metadata:_kMDItemUserTags"))
	data, err := cmd.CombinedOutput()
	var tags []string
	if err != nil || json.Unmarshal(data, &tags) != nil || !slices.Equal(tags, asset.Keywords) {
		t.Fatal(err, string(data))
	}
	if v := strings.TrimSuffix(string(read("com.longbai.test")), "\n"); v != asset.Title {
		t.Fatalf("attribute got %q, want %q", v, asset.Title)
	}
}
