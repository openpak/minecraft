package lcechunk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"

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

func TestWiiUToSwitch(t *testing.T) {
	c := syntheticColumns()[0]
	for _, y := range []int{1, 128, 255} {
		i := Idx(3, y, 11)
		c.Block[i], c.SkyLight[i], c.BlockLight[i] = 17<<4|3, 10, 7
	}
	c.Biome[27] = 5
	payload := Pack(c)
	p := make([]byte, 19)
	p[0], p[1], p[12], p[13], p[14] = 0x33, 1, 15, 255, 15
	binary.BigEndian.PutUint32(p[15:], 0x40000000|uint32(len(payload)))
	p = append(p, payload...)
	p = append(p, 0, 1, 1, 2, 3, 4, 5, 6)
	out, err := WiiUToSwitch(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := SwitchColumn(out)
	if err != nil || *got != *c || out[15]>>6 != 1 || !bytes.Equal(out[len(out)-8:], p[len(p)-8:]) {
		t.Fatalf("column or updates changed: %v", err)
	}
	if _, err := WiiUToSwitch(p[:len(p)-1]); err == nil {
		t.Fatal("accepted truncated updates")
	}
}

func TestLayeredTile(t *testing.T) {
	sec := make([]byte, 384)
	binary.LittleEndian.PutUint16(sec, 0xf000)
	binary.LittleEndian.PutUint16(sec[128:], 145)
	var c Column
	if err := parseSection(&c, nil, 0, sec); err != nil || c.Block[0] != 145 {
		t.Fatalf("base layer: %v", err)
	}
	sec[256] = 1
	if err := parseSection(&c, nil, 0, sec); !errors.Is(err, ErrLayeredTile) {
		t.Fatal("discarded secondary state")
	}
	if err := parseSection(&c, nil, 0, sec[:383]); err == nil {
		t.Fatal("accepted truncated layer")
	}
}

func TestLayeredPalette(t *testing.T) {
	for _, mode := range []int{7, 9} {
		bits := mode / 2
		sec := make([]byte, 128+(2<<bits)+16*bits)
		binary.LittleEndian.PutUint16(sec[126:], uint16(mode<<12))
		pal := sec[128:]
		binary.LittleEndian.PutUint16(pal[6:], 0x9101)
		binary.LittleEndian.PutUint16(pal[2<<bits-2:], 0x80)
		planes := pal[2<<bits:]
		planes[7], planes[15] = 1, 1
		for b := 0; b < bits; b++ {
			planes[(bits+b)*8+7] = 1
		}
		var col LayeredColumn
		if err := parseSection(&col.Primary, &col.Secondary, 15, sec); err != nil || col.Primary.Block[Voxels-1] != 0x9101 || col.Secondary[Voxels-1] != 0x80 {
			t.Fatalf("mode %d state mismatch: %v", mode, err)
		}
		if err := parseSection(&col.Primary, nil, 15, sec); !errors.Is(err, ErrLayeredTile) {
			t.Fatal("flattened active layer")
		}
		if err := parseSection(&col.Primary, &col.Secondary, 15, sec[:len(sec)-1]); err == nil {
			t.Fatal("short plane accepted")
		}
		clear(planes[bits*8:])
		if err := parseSection(&col.Primary, nil, 15, sec); err != nil {
			t.Fatal("empty layer", err)
		}
	}
}

func TestLayeredRoundTrip(t *testing.T) {
	c := new(LayeredColumn)
	for i := range c.Primary.Block {
		c.Primary.Block[i] = 0x9101
		if i >= 4096 {
			c.Secondary[i] = 0x80
		}
	}
	c.Secondary[Voxels-1] = 0x97
	c.Primary.Block[Idx(0, 0, 8)] = 0
	c.Secondary[Idx(0, 0, 8)] = 0x90
	got, err := UnpackLayers(c.Pack())
	if err != nil || *got != *c {
		t.Fatal("lost secondary or extended state", err)
	}
	clear(c.Secondary[:])
	flat, err := Unpack(Pack(&c.Primary))
	if err != nil || *flat != c.Primary {
		t.Fatal("uniform extended tile", err)
	}
}
