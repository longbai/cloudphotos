// Package mac provides explicit, opt-in access to Photos.app and PhotoKit.
package mac

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed scripts/bridge.swift
var swift []byte

//go:embed scripts/Optional.h
var optionalHeader []byte

//go:embed scripts/Info.plist
var plist []byte

//go:embed scripts/photos.js
var script string

type Request struct {
	Database  string   `json:"database,omitempty"`
	Resource  string   `json:"resource,omitempty"`
	Container string   `json:"container,omitempty"`
	Folders   []string `json:"folders,omitempty"`
	Action    string   `json:"action"`
	IDs       []string `json:"ids,omitempty"`
	Files     []string `json:"files,omitempty"`
}

func execute(input []byte, command string, args ...string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("requires macOS and Photos.app")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(command), err, stderr.String())
	}
	return data, nil
}

// Apply only supports reading the selection or revealing an item.
func Apply(r Request) ([]string, error) {
	if r.Action != "inspect" && r.Action != "show" {
		return nil, errors.New("unsupported Photos operation")
	}
	if r.Database != "" {
		if err := CheckLibrary(r.Database); err != nil {
			return nil, err
		}
	}
	return automation(r)
}

// Bridge is scoped to one CLI invocation and built lazily on the first request.
type Bridge struct {
	ActiveAlbums bool
	dir          string
	Database     string
}

func (b *Bridge) Close() error {
	if b.dir == "" {
		return nil
	}
	dir := b.dir
	b.dir = ""
	return os.RemoveAll(dir)
}
func (b *Bridge) run(args ...string) ([]byte, error) {
	if helperSHA256 != "" {
		path, err := verifiedHelper()
		if err != nil {
			return nil, err
		}
		return execute(nil, path, args...)
	}
	if b.dir == "" {
		dir, err := os.MkdirTemp("", "cloudphotos-bridge-")
		if err != nil {
			return nil, err
		}
		defer func() {
			if b.dir == "" {
				os.RemoveAll(dir)
			}
		}()
		for name, data := range map[string][]byte{"Optional.h": optionalHeader, "main.swift": swift, "Info.plist": plist} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				return nil, err
			}
		}
		_, err = execute(nil, "/usr/bin/swiftc", "-import-objc-header", filepath.Join(dir, "Optional.h"), filepath.Join(dir, "main.swift"), "-Xlinker", "-sectcreate", "-Xlinker", "__TEXT", "-Xlinker", "__info_plist", "-Xlinker", filepath.Join(dir, "Info.plist"), "-o", filepath.Join(dir, "bridge"))
		if err != nil {
			return nil, err
		}
		b.dir = dir
	}
	return execute(nil, filepath.Join(b.dir, "bridge"), args...)
}

// Preview requests an in-memory display image from the verified system library.
func (b *Bridge) Preview(id string, large bool) ([]byte, error) {
	if b.Database == "" {
		return nil, errors.New("preview requires a database")
	}
	kind := "thumb"
	if large {
		kind = "large"
	}
	return b.run(kind, id, "", b.Database)
}

func (b *Bridge) Download(uuid, kind, dir string) (string, error) {
	data, err := b.run(kind, uuid, dir, b.Database)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(data))
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", errors.New("invalid PhotoKit output")
	}
	return filepath.Join(dir, name), nil
}
func (b *Bridge) Albums(kind string) (map[string][]string, error) {
	if b.ActiveAlbums {
		if err := CheckLibrary(b.Database); err != nil {
			return nil, err
		}
		if !strings.HasSuffix(strings.ToLower(b.Database), ".photoslibrary/database/photos.sqlite") {
			return nil, errors.New("expected an open .photoslibrary bundle")
		}
	}
	data, err := b.run(kind, fmt.Sprint(b.ActiveAlbums), b.Database)
	if err != nil {
		return nil, err
	}
	var result map[string][]string
	err = json.Unmarshal(data, &result)
	return result, err
}

// Resources enumerates resource types without downloading their contents.
func (b *Bridge) Resources(id string) (map[string]bool, error) {
	data, err := b.run("list", id, "", b.Database)
	if err != nil {
		return nil, err
	}
	var kinds []string
	if err = json.Unmarshal(data, &kinds); err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, kind := range kinds {
		m[kind] = true
	}
	return m, nil
}

// Authorize checks PhotoKit access and the expected library before reading resources.
func (b *Bridge) Authorize() error {
	_, err := b.run("authorize", b.Database)
	return err
}
