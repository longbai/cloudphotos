package source

import (
	"bytes"
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

const MetadataWindow = 128 << 10

func ValidGPS(lat, lon *float64) bool {
	return lat != nil && lon != nil && *lat >= -90 && *lat <= 90 && *lon >= -180 && *lon <= 180 && (*lat != 0 || *lon != 0)
}

// Common QuickTime ©xyz and com.apple.quicktime.location.ISO6709 values.
var isoPosition = regexp.MustCompile(`([+-][0-9]{2}\.[0-9]+)([+-][0-9]{3}\.[0-9]+)(?:[+-][0-9]+(?:\.[0-9]+)?)?/`)

func VideoGPS(data []byte) (*float64, *float64) {
	for _, m := range isoPosition.FindAllSubmatch(data, -1) {
		lat, e1 := strconv.ParseFloat(string(m[1]), 64)
		lon, e2 := strconv.ParseFloat(string(m[2]), 64)
		if e1 == nil && e2 == nil && ValidGPS(&lat, &lon) {
			return &lat, &lon
		}
	}
	return VideoLoci(data)
}

func imageGPS(data []byte) (*float64, *float64) {
	return imageInfo(data, nil)
}
func imageInfo(data []byte, info *model.EXIF) (*float64, *float64) {
	// EXIF items in HEIF may contain a TIFF header without the JPEG APP1 prefix.
	for _, magic := range [][]byte{[]byte("II*\x00"), []byte("MM\x00*")} {
		rest := data
		for i := 0; i < 16; i++ {
			pos := bytes.Index(rest, magic)
			if pos < 0 {
				break
			}
			var tags model.EXIF
			_, _, lat, lon := parseTIFFInfo(rest[pos:], &tags)
			if info != nil && *info == (model.EXIF{}) {
				*info = tags
			}
			if ValidGPS(lat, lon) {
				return lat, lon
			}
			rest = rest[pos+4:]
		}
	}
	return nil, nil
}

// ReadMetadata requests only the ranges needed for image EXIF and video location.
func ReadMetadata(r model.Resource, fetch rangeReader) (x MetadataReading) {
	var tags model.EXIF
	x.Lat, x.Lon, x.Err = readMetadata(r, fetch, &tags)
	if tags != (model.EXIF{}) {
		x.EXIF = &tags
	}
	return x
}

func readMetadata(r model.Resource, fetch rangeReader, info *model.EXIF) (*float64, *float64, error) {
	ext := strings.ToLower(path.Ext(r.Name))
	video := videoExts[strings.TrimPrefix(ext, ".")]
	if r.Size <= 0 || (!video && !photoExts[strings.TrimPrefix(ext, ".")]) {
		return nil, nil, nil
	}
	n := min(int64(MetadataWindow), r.Size)
	heif := ext == ".heic" || ext == ".heif"
	if heif {
		n = min(n, 16<<10)
	}
	head, err := fetch(0, n)
	if err != nil {
		return nil, nil, err
	}
	read := func(b []byte) (*float64, *float64) { return imageInfo(b, info) }
	if video {
		read = VideoGPS
	}
	if heif {
		if len(findBox(head, "meta")) == 0 && r.Size > n {
			more, err := fetch(n, min(r.Size, MetadataWindow)-n)
			if err != nil {
				return nil, nil, err
			}
			head = append(head, more...)
			n = int64(len(head))
		}
		_, _, lat, lon, err := readHEIFInfo(head, r.Size, fetch, info)
		if err != nil || lat != nil {
			return lat, lon, err
		}
		if n < min(r.Size, MetadataWindow) {
			more, err := fetch(n, min(r.Size, MetadataWindow)-n)
			if err != nil {
				return nil, nil, err
			}
			head = append(head, more...)
			n = int64(len(head))
		}
	}
	lat, lon := read(head)
	if lat == nil && n < r.Size && (video || heif) {
		start := max(n, r.Size-MetadataWindow)
		tail, err := fetch(start, r.Size-start)
		if err != nil {
			return nil, nil, err
		}
		if start == n {
			tail = append(head, tail...)
		}
		lat, lon = read(tail)
	}
	if video && lat == nil && len(head) >= 8 && string(head[4:8]) == "ftyp" {
		return MovieMetadataGPS(head, r.Size, fetch)
	}
	return lat, lon, nil
}

type MetadataSource interface {
	ReadMetadataBatch(context.Context, []model.Resource, int) []MetadataReading
}
type MetadataReading struct {
	EXIF     *model.EXIF
	Lat, Lon *float64
	Err      error
}
