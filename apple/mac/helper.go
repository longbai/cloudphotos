package mac

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Set at link time by scripts/package-macos.sh. A regular go build uses swiftc.
var helperSHA256 string

func verifiedHelper() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(exe), "applephotos-bridge")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != helperSHA256 {
		return "", errors.New("PhotoKit helper checksum mismatch")
	}
	return path, nil
}
