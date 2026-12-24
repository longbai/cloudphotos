package source

import (
	"encoding/binary"
	"math"
	"testing"
)

func gpsTIFF() []byte {
	b := make([]byte, 128)
	copy(b, "II*\x00")
	u16 := func(i int, n uint16) { binary.LittleEndian.PutUint16(b[i:], n) }
	u32 := func(i int, n uint32) { binary.LittleEndian.PutUint32(b[i:], n) }
	u32(4, 8)
	u16(8, 1)
	u16(10, 0x8825)
	u16(12, 4)
	u32(14, 1)
	u32(18, 26)
	u16(26, 4)
	for j := 0; j < 4; j++ {
		i := 28 + j*12
		u16(i, uint16(j+1))
		if j%2 == 0 {
			u16(i+2, 2)
			u32(i+4, 2)
			b[i+8] = "SW"[j/2]
		} else {
			u16(i+2, 5)
			u32(i+4, 3)
			u32(i+8, uint32(80+24*(j/2)))
		}
	}
	for i, n := range []uint32{30, 15, 30, 120, 8, 0} {
		u32(80+8*i, n)
		u32(84+8*i, 1)
	}
	return b
}
func TestImageGPS(t *testing.T) {
	b := gpsTIFF()
	u16 := func(i int, n uint16) { binary.LittleEndian.PutUint16(b[i:], n) }
	u32 := func(i int, n uint32) { binary.LittleEndian.PutUint32(b[i:], n) }
	for _, prefix := range []string{"\xff\xd8\xff\xe1\x00\x88Exif\x00\x00", "ftypheicExif\x00\x00"} {
		lat, lon := imageGPS(append([]byte(prefix), b...))
		if lat == nil || lon == nil || math.Abs(*lat+30.258333) > 0.00001 || math.Abs(*lon+120.133333) > 0.00001 {
			t.Fatal("bad EXIF coordinates")
		}
	}
	u32(84, 0)
	if x, _ := imageGPS(b); x != nil {
		t.Fatal("invalid denominator")
	}
	u16(12, 2)
	imageGPS(b)
}

func TestVideoGPS(t *testing.T) {
	lat, lon := VideoGPS([]byte("©xyz+30.2590+120.1390+013.2/"))
	if lat == nil || lon == nil || *lat != 30.259 || *lon != 120.139 {
		t.Fatal("missing video coordinates")
	}
	for _, x := range []string{"+00.0+000.0/", "+99.0+120.0/", "-13.0+190.0/"} {
		if lat, _ := VideoGPS([]byte(x)); lat != nil {
			t.Fatal("invalid coords")
		}
	}
}

func imageGPS(data []byte) (*float64, *float64) {
	return imageInfo(data, nil)
}
