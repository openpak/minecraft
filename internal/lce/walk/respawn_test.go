package walk

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSwitchRespawn(t *testing.T) {
	settings := [6]byte{0, 192, 0, 0, 0, 6}
	for _, tc := range []struct {
		name  string
		level uint32
		at    int
	}{{"flat", 4, 25}, {"default", 63, 31}} {
		for _, look := range []byte{0, 1} {
			u := []byte{9, 0, 0, 0, byte(len(tc.name))}
			for _, c := range tc.name {
				u = append(u, 0, byte(c))
			}
			u = append(u, make([]byte, 27)...)
			u = append(u, look)
			if look != 0 {
				u = append(u, bytes.Repeat([]byte{7}, 32)...)
			}
			u = binary.BigEndian.AppendUint32(u, tc.level)
			nx := append([]byte(nil), u[:tc.at]...)
			nx = append(nx, settings[:]...)
			nx = append(nx, u[tc.at:len(u)-4]...)
			pos := make([]byte, 35)
			pos[0] = 0xd6
			pos[25] = 1
			for d, b := range map[Dialect][]byte{Switch: nx, WiiU: u} {
				for i := 0; i < len(b); i++ {
					if _, err := Next(b[:i], d); err == nil {
						t.Fatalf("%v accepted prefix %d", d, i)
					}
				}
				pp, rest, err := Walk(append(bytes.Clone(b), pos...), d)
				if err != nil || len(rest) != 0 || len(pp) != 2 || pp[1].ID != 0xd6 {
					t.Fatalf("%v lost position: %v", d, err)
				}
				var out, want []byte
				if d == Switch {
					out, err = new(SwitchHost).Convert(pp[0])
					want = u
				} else {
					out, err = (&WiiUHostToSwitch{Settings: settings}).Convert(pp[0])
					want = nx
				}
				if err != nil || !bytes.Equal(out, want) {
					t.Fatalf("%v %s look=%d: %x %v", d, tc.name, look, out, err)
				}
			}
			u[len(u)-1]++
			if _, err := convertRespawn(u, WiiU, settings); err == nil {
				t.Fatal("unrepresentable level accepted")
			}
		}
	}
}

func TestWiiUGlobalEntity(t *testing.T) {
	b := make([]byte, 18)
	b[0], b[4], b[5], b[17] = 0x47, 10, 1, 42
	p, err := Next(b, WiiU)
	if err != nil {
		t.Fatal(err)
	}
	out, err := new(WiiUHostToSwitch).Convert(p)
	if err != nil || !bytes.Equal(out, b) {
		t.Fatalf("global entity: %x %v", out, err)
	}
	if q, err := Next(out, Switch); err != nil || len(q.Raw) != len(b) {
		t.Fatalf("Switch global entity: %v", err)
	}
}

func TestSwitchFlatLogin(t *testing.T) {
	raw := make([]byte, 170)
	raw[0], raw[6] = 1, 10
	copy(raw[27:], []byte{0, 4, 0, 'f', 0, 'l', 0, 'a', 0, 't'})
	p, err := Next(raw, Switch)
	if err != nil {
		t.Fatal(err)
	}
	out, err := new(SwitchHost).Convert(p)
	if err != nil || binary.BigEndian.Uint32(out[len(out)-4:]) != 4 {
		t.Fatalf("flat login level: %v", err)
	}
}

func TestSwitchRespawnInvalidTypeLength(t *testing.T) {
	for d, size := range map[Dialect]int{WiiU: 37, Switch: 39} {
		b := make([]byte, size)
		b[0], b[3], b[4] = 9, 255, 255
		if _, err := convertRespawn(b, d, [6]byte{}); err == nil {
			t.Fatal("negative level type length accepted")
		}
	}
}
