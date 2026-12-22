package source

import "encoding/binary"

// GPMF records have an eight-byte header and a four-byte aligned payload.
// Limit nesting to DEVC/STRM and keep scale and fix local to one stream.
func gpmfFix(data []byte, depth int) (*float64, *float64) {
	var scale, samples []byte
	var fix uint32
	for len(data) >= 8 {
		key := string(data[:4])
		typ, width := data[4], int(data[5])
		n := width * int(binary.BigEndian.Uint16(data[6:]))
		padded := (n + 3) &^ 3
		if padded > len(data)-8 {
			return nil, nil
		}
		v := data[8 : 8+n]
		data = data[8+padded:]
		if depth < 2 {
			if typ == 0 && ((depth == 0 && key == "DEVC") || (depth == 1 && key == "STRM")) {
				if x, y := gpmfFix(v, depth+1); x != nil {
					return x, y
				}
			}
			continue
		}
		switch key {
		case "GPSF":
			if typ == 'L' && n == 4 {
				fix = binary.BigEndian.Uint32(v)
			}
		case "SCAL":
			if typ == 'l' && width == 4 && n >= 8 {
				scale = v
			}
		case "GPS5":
			if typ == 'l' && width == 20 {
				samples = v
			}
		}
	}
	if (fix != 2 && fix != 3) || scale == nil {
		return nil, nil
	}
	signed := func(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) }
	sx, sy := signed(scale), signed(scale[4:])
	if sx <= 0 || sy <= 0 {
		return nil, nil
	}
	for len(samples) >= 20 {
		lat, lon := signed(samples)/sx, signed(samples[4:])/sy
		if ValidGPS(&lat, &lon) {
			return &lat, &lon
		}
		samples = samples[20:]
	}
	return nil, nil
}

// Resolve non-fragmented gpmd samples in track order. The first locked
// position is a representative point, not necessarily the recording start.
func gpmfTrackGPS(trak []byte, size int64, fetch rangeReader) (*float64, *float64, error) {
	table := findBox(findBox(findBox(trak, "mdia"), "minf"), "stbl")
	desc := findBox(table, "stsd")
	if len(desc) < 16 || string(desc[12:16]) != "gpmd" {
		return nil, nil, nil
	}
	chunks := findBox(table, "stco")
	width := 4
	if chunks == nil {
		chunks = findBox(table, "co64")
		width = 8
	}
	sizes := findBox(table, "stsz")
	mapping := findBox(table, "stsc")
	if len(chunks) < 8 || len(sizes) < 12 || len(mapping) < 20 {
		return nil, nil, nil
	}
	u32 := func(b []byte) int64 { return int64(binary.BigEndian.Uint32(b)) }
	count, entries := u32(chunks[4:]), u32(mapping[4:])
	fixed, samples := u32(sizes[4:]), u32(sizes[8:])
	if count > int64((len(chunks)-8)/width) || entries < 1 || entries > int64((len(mapping)-8)/12) || u32(mapping[8:]) != 1 || fixed == 0 && samples > int64((len(sizes)-12)/4) {
		return nil, nil, nil
	}
	mapping = mapping[8 : 8+entries*12]
	chunks = chunks[8:]
	var index, total int64
	for chunk := int64(1); chunk <= count && index < samples; chunk++ {
		if len(mapping) >= 24 && u32(mapping[12:]) == chunk {
			mapping = mapping[12:]
		}
		per := u32(mapping[4:])
		if per == 0 || u32(mapping[8:]) != 1 {
			break
		}
		offset := u32(chunks)
		if width == 8 {
			offset = int64(binary.BigEndian.Uint64(chunks))
		}
		chunks = chunks[width:]
		for j := int64(0); j < per && index < samples; j++ {
			n := fixed
			if n == 0 {
				n = u32(sizes[12+4*index:])
			}
			index++
			total += n
			if index > 512 || total > 4<<20 || n > MetadataWindow || offset < 0 || n > size-offset {
				return nil, nil, nil
			}
			if n > 0 {
				packet, err := fetch(offset, n)
				if err != nil {
					return nil, nil, err
				}
				if x, y := gpmfFix(packet, 0); x != nil {
					return x, y, nil
				}
			}
			offset += n
		}
	}
	return nil, nil, nil
}
