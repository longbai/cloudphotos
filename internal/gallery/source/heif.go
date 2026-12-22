package source

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// HEIF metadata items need not lie near either end of mdat. Follow the
// Exif item ID in iinf/infe to its file-relative iloc extents.
type heifSpan struct{ offset, length int64 }

func findBox(buf []byte, kind string) []byte {
	for len(buf) >= 8 {
		n := uint64(binary.BigEndian.Uint32(buf))
		header := 8
		if n == 1 {
			if len(buf) < 16 {
				return nil
			}
			n = binary.BigEndian.Uint64(buf[8:])
			header = 16
		} else if n == 0 {
			n = uint64(len(buf))
		}
		if n < uint64(header) || n > uint64(len(buf)) {
			return nil
		}
		if string(buf[4:8]) == kind {
			return buf[header:n]
		}
		buf = buf[n:]
	}
	return nil
}

func exifItem(info []byte) (uint32, bool) {
	if len(info) < 6 {
		return 0, false
	}
	head := 6
	if info[0] != 0 {
		head = 8
	}
	if len(info) < head {
		return 0, false
	}
	for buf := info[head:]; len(buf) >= 8; {
		n := int(binary.BigEndian.Uint32(buf))
		if n < 8 || n > len(buf) {
			break
		}
		if string(buf[4:8]) == "infe" {
			item := buf[8:n]
			if len(item) >= 12 && item[0] == 2 && string(item[8:12]) == "Exif" {
				return uint32(binary.BigEndian.Uint16(item[4:])), true
			}
			if len(item) >= 14 && item[0] == 3 && string(item[10:14]) == "Exif" {
				return binary.BigEndian.Uint32(item[4:]), true
			}
		}
		buf = buf[n:]
	}
	return 0, false
}

func heifExif(head []byte, size int64) ([]heifSpan, error) {
	meta := findBox(head, "meta")
	if len(meta) < 4 {
		return nil, nil
	}
	id, found := exifItem(findBox(meta[4:], "iinf"))
	if !found {
		return nil, nil
	}
	loc := findBox(meta[4:], "iloc")
	bad := fmt.Errorf("invalid or unsupported HEIF Exif location")
	if len(loc) < 8 || loc[0] > 2 {
		return nil, bad
	}
	version := loc[0]
	offsetWidth, lengthWidth := loc[4]>>4, loc[4]&15
	baseWidth, indexWidth := loc[5]>>4, loc[5]&15
	if version == 0 {
		indexWidth = 0
	}
	loc = loc[6:]
	valid := true
	read := func(width byte) uint64 {
		if width > 8 || int(width) > len(loc) {
			valid = false
			return 0
		}
		var n uint64
		for _, b := range loc[:width] {
			n = n<<8 | uint64(b)
		}
		loc = loc[width:]
		return n
	}
	width := byte(2)
	if version == 2 {
		width = 4
	}
	count := read(width)
	for ; valid && count > 0; count-- {
		item := read(width)
		var method uint64
		if version > 0 {
			method = read(2) & 15
		}
		ref := read(2)
		base := read(baseWidth)
		parts := read(2)
		if item != uint64(id) {
			stride := uint64(indexWidth + offsetWidth + lengthWidth)
			if !valid || stride*parts > uint64(len(loc)) {
				return nil, bad
			}
			loc = loc[stride*parts:]
			continue
		}
		if !valid || method != 0 || ref != 0 || parts == 0 || parts > 32 || base > uint64(size) {
			return nil, bad
		}
		var spans []heifSpan
		for range parts {
			read(indexWidth)
			offset, n := read(offsetWidth), read(lengthWidth)
			if !valid || offset > uint64(size)-base || n == 0 || n > uint64(size)-base-offset {
				return nil, bad
			}
			spans = append(spans, heifSpan{int64(base + offset), int64(n)})
		}
		return spans, nil
	}
	return nil, bad
}

type rangeReader func(start, length int64) ([]byte, error)

// HEIF Exif starts with a big-endian offset relative to the end of that
// four-byte field. TIFF offsets are relative to the indicated TIFF header.
func readHEIFMeta(head []byte, size int64, fetch rangeReader) (string, string, *float64, *float64, error) {
	return readHEIFInfo(head, size, fetch, nil)
}
func readHEIFInfo(head []byte, size int64, fetch rangeReader, info *model.EXIF) (string, string, *float64, *float64, error) {
	spans, err := heifExif(head, size)
	if err != nil {
		return "", "", nil, nil, err
	}
	var data []byte
	for _, s := range spans {
		if s.length > 2<<20-int64(len(data)) {
			return "", "", nil, nil, fmt.Errorf("HEIF Exif exceeds metadata read limit")
		}
		for s.length > 0 {
			n := min(s.length, int64(MetadataWindow))
			var chunk []byte
			if s.offset+n <= int64(len(head)) {
				chunk = head[s.offset : s.offset+n]
			} else {
				chunk, err = fetch(s.offset, n)
				if err != nil {
					return "", "", nil, nil, err
				}
				if int64(len(chunk)) != n {
					return "", "", nil, nil, fmt.Errorf("short HEIF Exif range")
				}
			}
			data = append(data, chunk...)
			s.offset += n
			s.length -= n
		}
	}
	if len(data) >= 4 {
		start := 4 + int64(binary.BigEndian.Uint32(data))
		if start+8 <= int64(len(data)) {
			tiff := data[start:]
			if bytes.HasPrefix(tiff, []byte("II*\x00")) || bytes.HasPrefix(tiff, []byte("MM\x00*")) {
				local, off, lat, lon := parseTIFFInfo(tiff, info)
				return local, off, lat, lon, nil
			}
		}
	}
	// Some camera encoders store a bare TIFF or a JPEG-style Exif prefix.
	lat, lon := imageInfo(data, info)
	return "", "", lat, lon, nil
}
