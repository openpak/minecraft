package lcechunk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
)

// SwitchColumn reads a complete Switch Edition 1.0.17 block region. The
// height is variable. Each layer has 256 IDs and three nibble arrays.
// Block IDs are layer-major, while the nibble stores run vertically.
func SwitchColumn(packet []byte) (*Column, error) {
	invalid := errors.New("invalid Switch column")
	if len(packet) < 21 || packet[0] != 0x33 || packet[1] != 1 || binary.BigEndian.Uint16(packet[6:]) != 0 || packet[12] != 15 || packet[14] != 15 {
		return nil, invalid
	}
	h := int(packet[13]) + 1
	size := int(binary.BigEndian.Uint32(packet[15:]) & 0x3fffffff)
	if size > len(packet)-21 || len(packet) != 21+size+6*int(binary.BigEndian.Uint16(packet[19+size:])) {
		return nil, invalid
	}
	zr, err := zlib.NewReader(bytes.NewReader(packet[19 : 19+size]))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	n := 256 * h
	want := n*5/2 + 256
	encoded, err := io.ReadAll(io.LimitReader(zr, int64(want*2+1)))
	if err != nil || len(encoded) > want*2 {
		return nil, invalid
	}
	raw, err := unrleLimit(encoded, want)
	if err != nil || len(raw) != want {
		return nil, invalid
	}
	c := new(Column)
	for x := 0; x < 16; x++ {
		for z := 0; z < 16; z++ {
			for y := 0; y < h; y++ {
				i := Idx(x, y, z)
				k := (x*16+z)*h + y
				shift := 4 * (k % 2)
				c.Block[i] = uint16(raw[y*256+z*16+x])<<4 | uint16(raw[n+k/2]>>shift&15)
				c.BlockLight[i] = raw[n+n/2+k/2] >> shift & 15
				c.SkyLight[i] = raw[n*2+k/2] >> shift & 15
			}
			if packet[15]>>6 == 0 {
				for y := h; y < H; y++ {
					c.SkyLight[Idx(x, y, z)] = 15
				}
			}
		}
	}
	copy(c.Biome[:], raw[5*n/2:])
	return c, nil
}

// SwitchToWiiU converts a full-width column and retains trailing updates.
func SwitchToWiiU(packet []byte) ([]byte, error) {
	c, err := SwitchColumn(packet)
	if err != nil {
		return nil, err
	}
	payload := Pack(c)
	word := binary.BigEndian.Uint32(packet[15:])
	b := bytes.Clone(packet[:15])
	b[13] = 255
	b = binary.BigEndian.AppendUint32(b, word&0xc0000000|uint32(len(payload)))
	b = append(b, payload...)
	return append(b, packet[19+int(word&0x3fffffff):]...), nil
}

var ErrSwitchBlockRange = errors.New("Wii U block outside Switch column range")

// WiiUToSwitch encodes a full Wii U column in the Switch layer layout.
// Use the complete height so underground structures and light are preserved.
// Reject IDs which would alias another block when narrowed to one byte.
func WiiUToSwitch(packet []byte) ([]byte, error) {
	if len(packet) < 21 || packet[0] != 0x33 || packet[1] != 1 || binary.BigEndian.Uint16(packet[6:]) != 0 || packet[12] != 15 || packet[13] != 255 || packet[14] != 15 {
		return nil, errors.New("expected a full Wii U column")
	}
	word := binary.BigEndian.Uint32(packet[15:])
	end := 19 + int(word&0x3fffffff)
	if end+2 > len(packet) || end+2+6*int(binary.BigEndian.Uint16(packet[end:])) != len(packet) {
		return nil, errors.New("invalid Wii U column length")
	}
	c, err := Unpack(packet[19:end])
	if err != nil {
		return nil, err
	}
	raw := make([]byte, Voxels*5/2+W*W)
	for i, block := range c.Block {
		if block>>4 > 255 {
			return nil, ErrSwitchBlockRange
		}
		x, z, y := i/(W*H), (i/H)%W, i%H
		raw[(y*W+z)*W+x] = byte(block >> 4)
		shift := 4 * (i % 2)
		raw[Voxels+i/2] |= byte(block&15) << shift
		raw[Voxels*3/2+i/2] |= c.BlockLight[i] << shift
		raw[Voxels*2+i/2] |= c.SkyLight[i] << shift
	}
	copy(raw[Voxels*5/2:], c.Biome[:])
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	zw.Write(rle(raw))
	zw.Close()
	out := bytes.Clone(packet[:15])
	out = binary.BigEndian.AppendUint32(out, word&0xc0000000|uint32(compressed.Len()))
	out = append(out, compressed.Bytes()...)
	return append(out, packet[end:]...), nil
}
