package source

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func heifBox(name string, payload []byte) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint32(b, uint32(8+len(payload)))
	copy(b[4:], name)
	return append(b, payload...)
}

func heifFixture() []byte {
	info := heifBox("infe", append([]byte{2, 0, 0, 0, 0, 16, 0, 0}, []byte("Exif\x00")...))
	iinf := heifBox("iinf", append([]byte{0, 0, 0, 0, 0, 1}, info...))
	exif := append([]byte{0, 0, 0, 6, 'E', 'x', 'i', 'f', 0, 0}, gpsTIFF()...)
	loc := []byte{1, 0, 0, 0, 0x44, 0x40, 0, 2}
	for _, id := range []byte{3, 16} {
		loc = append(loc, 0, id, 0, 0, 0, 0, 0, 0, 0, 1, 0, 1)
		loc = binary.BigEndian.AppendUint32(loc, 3*MetadataWindow-1)
		loc = binary.BigEndian.AppendUint32(loc, uint32(len(exif)))
	}
	meta := heifBox("meta", append(append(make([]byte, 4), heifBox("iloc", loc)...), iinf...))
	b := make([]byte, 6*MetadataWindow)
	h := append(heifBox("ftyp", []byte("heic")), meta...)
	copy(b, h)
	copy(b[3*MetadataWindow:], exif)
	return b
}

func TestHEIFMiddleExif(t *testing.T) {
	b := heifFixture()
	read := func(start, n int64) ([]byte, error) {
		if start != 3*MetadataWindow || n != 138 {
			t.Fatalf("unexpected range %d+%d", start, n)
		}
		return b[start : start+n], nil
	}
	_, _, x, y, err := readHEIFMeta(b[:16384], int64(len(b)), read)
	if err != nil || x == nil || math.Abs(*x+30.258333) > 1e-5 || math.Abs(*y+120.133333) > 1e-5 {
		t.Fatal("missing HEIC GPS", err)
	}
	if _, err := heifExif(b[:16384], 2*MetadataWindow); err == nil {
		t.Fatal("accepted out-of-file extent")
	}
	fail := errors.New("failed range")
	if _, _, _, _, err = readHEIFMeta(b[:16384], int64(len(b)), func(int64, int64) ([]byte, error) { return nil, fail }); !errors.Is(err, fail) {
		t.Fatal("range failure must remain retryable")
	}
	dir := t.TempDir()
	if err = os.WriteFile(filepath.Join(dir, "test.HEIC"), b, 0600); err != nil {
		t.Fatal(err)
	}
	src, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	assets, _, err := src.ListAssets(context.Background(), "")
	if err != nil || len(assets) != 1 || assets[0].Latitude == nil || *assets[0].Latitude != *x {
		t.Fatal("offline HEIC", err)
	}
}

func readHEIFMeta(head []byte, size int64, fetch rangeReader) (string, string, *float64, *float64, error) {
	return readHEIFInfo(head, size, fetch, nil)
}
