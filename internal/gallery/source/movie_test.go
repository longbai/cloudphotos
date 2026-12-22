package source

import (
	"encoding/binary"
	"errors"
	"testing"
)

func testLoci(role byte, lon, lat float64) []byte {
	b := []byte{0, 0, 0, 0, 0, 0, 'A', 0, role}
	for _, v := range []float64{lon, lat, 0} {
		b = binary.BigEndian.AppendUint32(b, uint32(int32(v*65536)))
	}
	return heifBox("loci", append(b, []byte("earth\x00\x00")...))
}

func TestVideoLoci(t *testing.T) {
	good := testLoci(0, -122.5, 38.25)
	for _, data := range [][]byte{good, append(testLoci(2, 1, 2), good...), append([]byte("abcd"), good...)} {
		x, y := VideoGPS(data)
		if x == nil || *x != 38.25 || *y != -122.5 {
			t.Fatalf("incorrect 3GPP fix")
		}
	}
	for _, bad := range [][]byte{testLoci(1, 1, 2), testLoci(2, 1, 2), testLoci(0, 0, 0), testLoci(0, 181, 45), testLoci(0, 22, 91), good[:len(good)-1]} {
		if x, _ := VideoGPS(bad); x != nil {
			t.Fatal("accepted non-shooting or invalid location")
		}
	}
}

func TestMiddleMovieLocation(t *testing.T) {
	head := heifBox("ftyp", []byte("isom"))
	movie := append(head, heifBox("mdat", make([]byte, MetadataWindow*2))...)
	moov := append(heifBox("trak", make([]byte, 10000)), heifBox("udta", testLoci(0, 100.25, -22.5))...)
	movie = append(movie, heifBox("moov", moov)...)
	movie = append(movie, heifBox("free", make([]byte, MetadataWindow))...)
	x, y, err := MovieMetadataGPS(movie[:MetadataWindow], int64(len(movie)), func(off, n int64) ([]byte, error) {
		if off < MetadataWindow || n > MetadataWindow {
			t.Fatal("bad range")
		}
		return movie[off : off+n], nil
	})
	if err != nil || x == nil || *x != -22.5 || *y != 100.25 {
		t.Fatal("missed middle location", err)
	}
	want := errors.New("retry")
	if _, _, err := MovieMetadataGPS(movie[:MetadataWindow], int64(len(movie)), func(off, n int64) ([]byte, error) { return nil, want }); !errors.Is(err, want) {
		t.Fatal("range errors must be retryable")
	}
}

func TestGoProFirstLockedSample(t *testing.T) {
	words := func(values ...int32) []byte {
		var data []byte
		for _, v := range values {
			data = binary.BigEndian.AppendUint32(data, uint32(v))
		}
		return data
	}
	field := func(key string, typ, step byte, payload []byte) []byte {
		header := append([]byte(key), typ, step, 0, byte(len(payload)/int(step)))
		return append(header, payload...)
	}
	packet := func(fix int32) []byte {
		data := field("GPSF", 'L', 4, words(fix))
		data = append(data, field("SCAL", 'l', 4, words(1000, 1000, 100, 100, 100))...)
		data = append(data, field("GPS5", 'l', 20, words(-12500, 113500, 0, 0, 0))...)
		return field("DEVC", 0, 1, field("STRM", 0, 1, data))
	}
	invalid, valid := packet(0), packet(3)
	if x, _ := gpmfFix(invalid, 0); x != nil {
		t.Fatal("used unlocked fix")
	}
	for i := range valid {
		if x, _ := gpmfFix(valid[:i], 0); x != nil {
			t.Fatal("used truncated sample")
		}
	}
	table := heifBox("stsd", append(words(0, 1, 16), []byte("gpmd00000000")...))
	table = append(table, heifBox("stco", words(0, 1, 2000))...)
	table = append(table, heifBox("stsc", words(0, 1, 1, 2, 1))...)
	table = append(table, heifBox("stsz", words(0, 0, 2, int32(len(invalid)), int32(len(valid))))...)
	trak := heifBox("mdia", heifBox("minf", heifBox("stbl", table)))
	data := append(invalid, valid...)
	x, y, err := gpmfTrackGPS(trak, 3000, func(start, n int64) ([]byte, error) { return data[start-2000 : start-2000+n], nil })
	if err != nil || x == nil || *x != -12.5 || *y != 113.5 {
		t.Fatal("missing first locked point", err)
	}
}
