package testdata

import "encoding/binary"

func CameraFixture() []byte {
	b := make([]byte, 148)
	copy(b, "II*\x00")
	u16 := func(i int, n uint16) { binary.LittleEndian.PutUint16(b[i:], n) }
	u32 := func(i int, n uint32) { binary.LittleEndian.PutUint32(b[i:], n) }
	u32(4, 8)
	u16(8, 2)
	u16(10, 0x110)
	u16(12, 2)
	u32(14, 4)
	copy(b[18:], "Cam")
	u16(22, 0x8769)
	u16(24, 4)
	u32(26, 1)
	u32(30, 38)
	u16(38, 5)
	u16(40, 0xa434)
	u16(42, 2)
	u32(44, 6)
	u32(48, 104)
	copy(b[104:], "Prime")
	for i, tag := range []uint16{0x920a, 0x829d, 0xa404} {
		off := 52 + i*12
		u16(off, tag)
		u16(off+2, 5)
		u32(off+4, 1)
		u32(off+8, uint32(112+i*8))
		u32(112+i*8, []uint32{473, 17, 2}[i])
		u32(116+i*8, []uint32{100, 10, 1}[i])
	}
	u16(88, 0xa405)
	u16(90, 3)
	u32(92, 1)
	u16(96, 52)
	return append([]byte("\xff\xd8\xff\xe1\x00\x9cExif\x00\x00"), b...)
}
