package mac

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CheckLibrary verifies that Photos.app holds the requested database open.
// Fail closed on missing process visibility or multiple libraries.
func CheckLibrary(expected string) error {
	if expected == "" {
		return errors.New("missing expected database")
	}
	if _, err := automation(Request{Action: "authorize"}); err != nil {
		return err
	}
	data, err := execute(nil, "/usr/sbin/lsof", "-nP", "-a", "-c", "/^Photos$/", "-Fn")
	if err != nil {
		return fmt.Errorf("cannot verify active Photos library: %w", err)
	}
	return checkOpen(expected, string(data))
}

func checkOpen(expected, listing string) error {
	want, err := os.Stat(expected)
	if err != nil {
		return err
	}
	found := false
	for _, line := range strings.Split(listing, "\n") {
		if !strings.HasPrefix(line, "n/") || !strings.HasSuffix(line, "/database/Photos.sqlite") {
			continue
		}
		actual, err := os.Stat(line[1:])
		if err != nil || !os.SameFile(want, actual) {
			return fmt.Errorf("active Photos database %q differs from %q", line[1:], expected)
		}
		found = true
	}
	if !found {
		return errors.New("could not identify Photos.app database, refusing operation")
	}
	return nil
}

func automation(r Request) ([]string, error) {
	input, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	b, err := execute(input, "/usr/bin/osascript", "-l", "JavaScript", "-e", script)
	if err != nil {
		return nil, err
	}
	var ids []string
	err = json.Unmarshal(b, &ids)
	return ids, err
}

// Export retrieves a missing file through the active Photos application.
func Export(database, id, kind, dir string) (string, error) {
	if err := CheckLibrary(database); err != nil {
		return "", err
	}
	if kind == "aae" {
		return "", errors.New("Photos export does not support adjustment data")
	}
	scratch, err := os.MkdirTemp(dir, "photos-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	_, err = automation(Request{Action: "export", IDs: []string{id}, Files: []string{scratch}, Resource: kind})
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(scratch)
	if err != nil {
		return "", err
	}
	var path string
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		movie := ext == ".mov" || ext == ".mp4" || ext == ".m4v"
		raw := strings.Contains(" .dng .cr2 .cr3 .nef .arw .raf .raw .rw2 .orf .pef ", " "+ext+" ")
		if ext == ".aae" || ext == ".xmp" || (kind == "live" || kind == "edited-live") && !movie || kind == "raw" && !raw || (kind == "original" || kind == "edited") && len(entries) > 1 && (movie || raw) {
			continue
		}
		if path != "" {
			return "", errors.New("ambiguous Photos export")
		}
		path = filepath.Join(scratch, e.Name())
	}
	if path == "" {
		return "", fmt.Errorf("no %s in Photos export", kind)
	}
	dest := filepath.Join(dir, "photos"+filepath.Ext(path))
	return dest, os.Rename(path, dest)
}
