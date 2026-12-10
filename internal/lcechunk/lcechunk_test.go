package lcechunk

import (
	"testing"
)

func syntheticColumns() []*Column {
	var out []*Column
	for i := 0; i < 2; i++ {
		c := &Column{}
		for x := 0; x < W; x++ {
			for z := 0; z < W; z++ {
				c.Block[Idx(x, 0, z)] = 7 << 4
				c.Block[Idx(x, 1, z)] = 1 << 4
				c.Block[Idx(x, 255, z)] = 0
				c.SkyLight[Idx(x, 255, z)] = 15
			}
		}
		out = append(out, c)
	}
	return out
}

func TestCaptureDecodes(t *testing.T) {
	for i, col := range syntheticColumns() {
		c, err := Unpack(Pack(col))
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		for x := 0; x < W; x++ {
			for z := 0; z < W; z++ {
				if c.Block[Idx(x, 0, z)]>>4 != 7 {
					t.Fatalf("chunk %d: (%d,0,%d) = %#x, want bedrock", i, x, z, c.Block[Idx(x, 0, z)])
				}
				if c.Block[Idx(x, 255, z)] != 0 || c.SkyLight[Idx(x, 255, z)] != 15 {
					t.Fatalf("chunk %d: top of column not open sky", i)
				}
			}
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for i, col := range syntheticColumns() {
		c, err := Unpack(Pack(col))
		if err != nil {
			t.Fatal(err)
		}
		d, err := Unpack(Pack(c))
		if err != nil {
			t.Fatalf("chunk %d repack: %v", i, err)
		}
		if *c != *d {
			t.Fatalf("chunk %d: repacked column differs", i)
		}
	}
}

func TestRLE(t *testing.T) {
	in := []byte{0xFF, 1, 1, 1, 1, 1, 0xFF, 0xFF, 0xFF, 0xFF, 2, 0xFF, 0xFF}
	out, err := unrle(rle(in))
	if err != nil || string(out) != string(in) {
		t.Fatalf("got %x err %v", out, err)
	}
}
