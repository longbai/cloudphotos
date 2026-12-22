package source

import (
	"bytes"
	"encoding/binary"
)

// 3GPP LocationInformationBox: FullBox, language, zero-terminated name,
// role, longitude, latitude, altitude, astronomical body and notes. Only
// role 0 describes the recording position. Coordinates are signed 16.16.
func VideoLoci(data []byte) (*float64, *float64) {
	for len(data) >= 8 {
		i := bytes.Index(data[4:], []byte("loci"))
		if i < 0 {
			break
		}
		b := data[i:]
		data = b[8:]
		n := int64(binary.BigEndian.Uint32(b))
		if n < 30 || n > int64(len(b)) || binary.BigEndian.Uint32(b[8:]) != 0 {
			continue
		}
		payload := b[14:n]
		end := bytes.IndexByte(payload, 0)
		if end < 0 || len(payload)-end < 16 || payload[end+1] != 0 {
			continue
		}
		coords := payload[end+2:]
		body, _, ok := bytes.Cut(coords[12:], []byte{0})
		if !ok || len(body) > 0 && !bytes.EqualFold(body, []byte("earth")) || coords[len(coords)-1] != 0 {
			continue
		}
		lon := float64(int32(binary.BigEndian.Uint32(coords))) / 65536
		lat := float64(int32(binary.BigEndian.Uint32(coords[4:]))) / 65536
		if ValidGPS(&lat, &lon) {
			return &lat, &lon
		}
	}
	return nil, nil
}

// Follow box sizes through moov, skipping the audio/video payload. Bound
// requests even on malformed or highly fragmented files.
func MovieMetadataGPS(head []byte, size int64, fetch rangeReader) (*float64, *float64, error) {
	var start, base int64
	end := size
	buf := head
	budget := 12
	var track []byte
	for i := 0; i < 128 && start+8 <= end && budget > 0; i++ {
		if start-base+16 > int64(len(buf)) {
			var err error
			budget--
			buf, err = fetch(start, min(end-start, 4096))
			if err != nil {
				return nil, nil, err
			}
			base = start
		}
		b := buf[start-base:]
		n := int64(binary.BigEndian.Uint32(b))
		h := int64(8)
		if n == 1 && len(b) >= 16 {
			h = 16
			n = int64(binary.BigEndian.Uint64(b[8:]))
		} else if n == 0 {
			n = end - start
		}
		if n < h || n > end-start {
			break
		}
		switch string(b[4:8]) {
		case "moov":
			end = start + n
			start += h
			continue
		case "trak":
			if n <= MetadataWindow && bytes.Contains(b[:min(n, int64(len(b)))], []byte("gpmd")) {
				if n > int64(len(b)) {
					if budget == 0 {
						break
					}
					budget--
					var err error
					b, err = fetch(start, n)
					if err != nil {
						return nil, nil, err
					}
				}
				track = b[h:n]
			}
		case "udta", "meta":
			if n > int64(len(b)) {
				if budget == 0 {
					break
				}
				budget--
				var err error
				b, err = fetch(start, min(n, MetadataWindow))
				if err != nil {
					return nil, nil, err
				}
			} else {
				b = b[:n]
			}
			if x, y := VideoGPS(b); x != nil {
				return x, y, nil
			}
		}
		start += n
	}
	if track != nil {
		return gpmfTrackGPS(track, size, fetch)
	}
	return nil, nil, nil
}
