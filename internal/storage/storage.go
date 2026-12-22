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
	OPPO   Provider = "oppo"
	Huawei Provider = "huawei"
	Baidu  Provider = "baidu"
)

func (p Provider) Dir() (string, error) {
	if p != Apple && p != Huawei && p != Baidu && p != OPPO {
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

// AddressDB resolves one gazetteer for all providers. Keep using an existing
// Huawei database in place so custom entries survive upgrades without copying.
func AddressDB() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(home, ".cloudphotos")
	shared := filepath.Join(root, "addresses.sqlite")
	for _, path := range []string{shared, filepath.Join(root, "huawei", "addresses.sqlite")} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	return shared, nil
}
