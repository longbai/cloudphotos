package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// SaveSession atomically publishes a private session after account validation.
func SaveSession(dir string, value any) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err = enc.Encode(value); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "session.json"))
}

// RemoveSession only removes the current profile's local credentials.
func RemoveSession(dir string) error {
	err := os.Remove(filepath.Join(dir, "session.json"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
