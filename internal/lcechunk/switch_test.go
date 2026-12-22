package lcechunk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"testing"
)

func TestSwitchColumn(t *testing.T) {
	const height = 84
	n := height * 256
	b := make([]byte, n*5/2+256)
	x, y, z := 3, 65, 11
	b[y*256+z*16+x] = 17
	k := ((x*16+z)*height + y) / 2
	b[n+k] = 0x20
	b[n+n/2+k] = 0x70
	b[2*n+k] = 0x90
	b[len(b)-1] = 4
	var payload bytes.Buffer
	w := zlib.NewWriter(&payload)
	w.Write(rle(b))
	w.Close()
	p := make([]byte, 19)
	p[0], p[1], p[12], p[13], p[14] = 0x33, 1, 15, height-1, 15
	binary.BigEndian.PutUint32(p[15:], uint32(payload.Len()))
	p = append(p, payload.Bytes()...)
	p = append(p, 0, 0)
	out, err := SwitchToWiiU(p)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Unpack(out[19 : len(out)-2])
	if err != nil {
		t.Fatal(err)
	}
	i := Idx(x, y, z)
	if c.Block[i] != 17<<4|2 || c.BlockLight[i] != 7 || c.SkyLight[i] != 9 || c.Biome[255] != 4 || c.SkyLight[Idx(x, 100, z)] != 15 || out[13] != 255 {
		t.Fatal("column did not survive conversion")
	}
	p[13]--
	if _, err = SwitchColumn(p); err == nil {
		t.Fatal("accepted incorrect height")
	}
}
