// Package storage defines the private per-provider data layout.
package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

type Provider string

const (
	Apple  Provider = "apple"
	Apple2 Provider = "apple2"
	OPPO   Provider = "oppo"
	Huawei Provider = "huawei"
	Baidu  Provider = "baidu"
	Xiaomi Provider = "xiaomi"
)

func (p Provider) Dir() (string, error) {
	if p != Apple && p != Apple2 && p != Huawei && p != Baidu && p != OPPO && p != Xiaomi {
		return "", fmt.Errorf("invalid provider %q", p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cloudphotos", string(p)), nil
}

var profileRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func ValidProfile(name string) bool { return profileRe.MatchString(name) }

// ProfileDir resolves a validated profile relative to the provider directory.
func ProfileDir(root, profile string) string {
	if profile == "default" {
		return root
	}
	return filepath.Join(root, "profiles", profile)
}
