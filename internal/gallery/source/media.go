package source

import (
	"bytes"
	"encoding/binary"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

var photoExts = map[string]bool{
	"jpg": true, "jpeg": true, "heic": true, "heif": true, "png": true, "gif": true,
	"webp": true, "bmp": true, "tif": true, "tiff": true, "dng": true, "arw": true,
	"cr2": true, "cr3": true, "nef": true, "raf": true, "orf": true, "rw2": true,
}

var videoExts = map[string]bool{
	"mp4": true, "mov": true, "m4v": true, "3gp": true, "mkv": true, "avi": true,
}

// IndexFileName is the optional metadata file at the root of a directory or ZIP source.
const IndexFileName = "cloudphotos-index.json"

// mediaType classifies a file name as photo, video or "" (ignored).
func mediaType(name string) string {
	base := path.Base(name)
	if strings.HasPrefix(base, ".") {
		return ""
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(base), "."))
	switch {
	case photoExts[ext]:
		return model.TypePhoto
	case videoExts[ext]:
		return model.TypeVideo
	}
	return ""
}

func isJPEG(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".jpg" || ext == ".jpeg"
}

var nameTimeRe = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)\d{2})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])[_-]?([01]\d|2[0-3])([0-5]\d)([0-5]\d)`)

// timeFromName extracts a local capture time from names like IMG_20250301_101500.jpg.
func timeFromName(name string) string {
	m := nameTimeRe.FindStringSubmatch(path.Base(name))
	if m == nil {
		return ""
	}
	return m[1] + "-" + m[2] + "-" + m[3] + "T" + m[4] + ":" + m[5] + ":" + m[6]
}

// exifMeta reads DateTimeOriginal, OffsetTimeOriginal and GPS coordinates from the head of a JPEG.
func exifMeta(r io.Reader, info *model.EXIF) (local, offset string, lat, lon *float64) {
	head := make([]byte, 128*1024)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	if len(head) < 4 || head[0] != 0xFF || head[1] != 0xD8 {
		return "", "", nil, nil
	}
	i := 2
	for i+4 <= len(head) {
		if head[i] != 0xFF {
			return "", "", nil, nil
		}
		marker := head[i+1]
		if marker == 0xD9 || marker == 0xDA {
			return "", "", nil, nil
		}
		segLen := int(binary.BigEndian.Uint16(head[i+2:]))
		start, end := i+4, i+2+segLen
		if segLen < 2 || end > len(head) {
			return "", "", nil, nil
		}
		if marker == 0xE1 && bytes.HasPrefix(head[start:end], []byte("Exif\x00\x00")) {
			return parseTIFFInfo(head[start+6:end], info)
		}
		i = end
	}
	return "", "", nil, nil
}

func parseTIFFInfo(b []byte, info *model.EXIF) (local, offset string, lat, lon *float64) {
	if len(b) < 8 {
		return "", "", nil, nil
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return "", "", nil, nil
	}
	readIFD := func(off uint32) map[uint16][]byte {
		out := map[uint16][]byte{}
		if int(off)+2 > len(b) {
			return out
		}
		n := int(bo.Uint16(b[off:]))
		for k := 0; k < n; k++ {
			e := int(off) + 2 + k*12
			if e+12 > len(b) {
				break
			}
			tag := bo.Uint16(b[e:])
			typ := bo.Uint16(b[e+2:])
			cnt := bo.Uint32(b[e+4:])
			switch typ {
			case 2: // ASCII
				if cnt <= 4 {
					out[tag] = b[e+8 : e+8+int(cnt)]
				} else {
					vo := bo.Uint32(b[e+8:])
					if int(vo)+int(cnt) <= len(b) {
						out[tag] = b[vo : vo+cnt]
					}
				}
			case 3: // SHORT
				if cnt == 1 {
					out[tag] = b[e+8 : e+10]
				}
			case 4: // LONG
				out[tag] = b[e+8 : e+12]
			case 5: // RATIONAL (8 bytes each)
				sz := int(cnt) * 8
				vo := bo.Uint32(b[e+8:])
				if sz > 0 && int(vo)+sz <= len(b) {
					out[tag] = b[vo : int(vo)+sz]
				}
			}
		}
		return out
	}
	ifd0 := readIFD(bo.Uint32(b[4:]))
	text := func(v []byte) string {
		if len(v) > 1024 {
			return ""
		}
		return strings.Trim(string(v), "\x00 ")
	}
	if info != nil {
		info.Make, info.Model = text(ifd0[0x010f]), text(ifd0[0x0110])
	}
	if ptr := ifd0[0x8769]; len(ptr) == 4 {
		exif := readIFD(bo.Uint32(ptr))
		if info != nil {
			rational := func(v []byte) float64 {
				if len(v) != 8 || bo.Uint32(v[4:]) == 0 {
					return 0
				}
				return float64(bo.Uint32(v)) / float64(bo.Uint32(v[4:]))
			}
			info.LensMake, info.LensModel = text(exif[0xa433]), text(exif[0xa434])
			info.DigitalZoomRatio = rational(exif[0xa404])
			if v := exif[0xa405]; len(v) == 2 {
				info.FocalLength35mm = bo.Uint16(v)
			}
			info.FocalLength = rational(exif[0x920a])
			info.FNumber = rational(exif[0x829d])
			info.ExposureTime = rational(exif[0x829a])
			if v := exif[0x8827]; len(v) == 2 {
				info.ISO = bo.Uint16(v)
			}
		}
		dt := strings.TrimRight(string(exif[0x9003]), "\x00 ")
		if len(dt) == 19 && dt[4] == ':' && dt[7] == ':' {
			cand := dt[0:4] + "-" + dt[5:7] + "-" + dt[8:10] + "T" + dt[11:19]
			if !strings.HasPrefix(cand, "0000") {
				local = cand
				off := strings.TrimRight(string(exif[0x9011]), "\x00 ")
				if len(off) == 6 && (off[0] == '+' || off[0] == '-') {
					offset = off
				}
			}
		}
	}
	if info != nil {
		info.DateTimeOriginal, info.OffsetTimeOriginal = local, offset
	}
	if ptr := ifd0[0x8825]; len(ptr) == 4 {
		gps := readIFD(bo.Uint32(ptr))
		lat = parseGPSCoord(bo, gps[0x0002], string(gps[0x0001]), "S")
		lon = parseGPSCoord(bo, gps[0x0004], string(gps[0x0003]), "W")
		if lat == nil || lon == nil {
			lat, lon = nil, nil
		}
	}
	return local, offset, lat, lon
}

func parseGPSCoord(bo binary.ByteOrder, raw []byte, ref, negRef string) *float64 {
	if len(raw) < 24 {
		return nil
	}
	rat := func(off int) (float64, bool) {
		num := bo.Uint32(raw[off:])
		den := bo.Uint32(raw[off+4:])
		if den == 0 {
			return 0, false
		}
		return float64(num) / float64(den), true
	}
	d, ok1 := rat(0)
	m, ok2 := rat(8)
	s, ok3 := rat(16)
	if !ok1 || !ok2 || !ok3 {
		return nil
	}
	val := d + m/60.0 + s/3600.0
	if strings.HasPrefix(strings.ToUpper(strings.TrimRight(ref, "\x00 ")), negRef) {
		val = -val
	}
	return &val
}
