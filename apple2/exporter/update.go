package exporter

import (
	"bytes"
	"crypto/sha256"

	"io"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/apple2/photos"
)

// A name match alone is insufficient: unrelated photos can share a filename.
func unchanged(src, dst *os.Root, name, source string, a photos.Asset, sidecar string) (bool, error) {
	st, err := dst.Lstat(name)
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() {
		return false, nil
	}
	rel, err := filepath.Rel(src.Name(), source)
	if err != nil {
		return false, err
	}
	original, err := src.Stat(rel)
	if err != nil {
		return false, err
	}
	if st.Size() != original.Size() {
		return false, nil
	}
	if sidecar != "" {
		data, err := sidecarData(sidecar, a)
		if err != nil {
			return false, err
		}

		meta, err := dst.Lstat(name + "." + sidecar)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !meta.Mode().IsRegular() || meta.Size() != int64(len(data)) {
			return false, nil
		}
		old, err := dst.ReadFile(name + "." + sidecar)
		if err != nil || !bytes.Equal(data, old) {
			return false, err
		}
	}
	left, err := digest(src, rel)
	if err != nil {
		return false, err
	}
	right, err := digest(dst, name)
	return bytes.Equal(left, right), err
}

func digest(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}
