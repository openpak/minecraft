package walk

import (
	"bytes"
	"os"
	"testing"
)

func TestSwitchHostStream(t *testing.T) {
	f := os.Getenv("MC_SWITCH_STREAM")
	if f == "" {
		t.Skip("set MC_SWITCH_STREAM to a Switch host channel 1 stream")
	}
	b, e := os.ReadFile(f)
	if e != nil {
		t.Fatal(e)
	}
	packets, rest, e := Walk(b, Switch)
	if len(rest) > 0 || e != nil {
		t.Fatalf("%d leftover, %v", len(rest), e)
	}
	var ids UIDMap
	var spawn bool
	for _, p := range packets {
		out, e := SwitchHostPacket(p, &ids)
		if e != nil {
			t.Fatal(e)
		}
		q, e := Next(out, WiiU)
		if e != nil || len(q.Raw) != len(out) {
			t.Fatalf("id %x %d/%d %v", p.ID, len(q.Raw), len(out), e)
		}
		if q.ID == 0xd6 {
			spawn = true
		}
	}
	if !spawn {
		t.Fatal("missing spawn position")
	}
}

func TestSwitchLogin(t *testing.T) {
	raw := make([]byte, 162)
	raw[0] = 1
	raw[6] = 10
	p, err := Next(raw, Switch)
	if err != nil || len(p.Raw) != len(raw) {
		t.Fatal(err)
	}
	raw[p.UIDs[0]] = 1
	ids := new(UIDMap)
	out, err := SwitchHostPacket(p, ids)
	if err != nil {
		t.Fatal(err)
	}
	q, err := Next(out, WiiU)
	if err != nil || len(q.Raw) != len(out) || len(q.UIDs) != 2 || q.Raw[q.UIDs[0]] != 1 {
		t.Fatal("invalid converted login")
	}
}

func TestSwitchTeleport(t *testing.T) {
	// Two-byte entity id, three signed positions, rotation and ground flag.
	raw := []byte{0x22, 0x80, 1, 0xff, 0xff, 0x80, 0, 0, 0, 0, 64, 0, 0, 0x7f, 0xff, 0xc0, 0x40, 1}
	stream := append(bytes.Clone(raw), 0x23, 1, 0)
	ps, rest, err := Walk(stream, Switch)
	if err != nil || len(rest) != 0 || len(ps) != 2 || ps[1].ID != 0x23 {
		t.Fatalf("teleport lost alignment: %v", err)
	}
	out, err := SwitchHostPacket(ps[0], new(UIDMap))
	want := []byte{0x22, 0x80, 1, 0x80, 0, 0, 64, 0x7f, 0xff, 0xc0, 0x40, 1}
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("got %x, err %v", out, err)
	}
	if p, err := Next(out, WiiU); err != nil || len(p.Raw) != len(out) {
		t.Fatal("invalid Wii U teleport")
	}
	stream[13] = 0x80
	if _, err := SwitchHostPacket(ps[0], new(UIDMap)); err == nil {
		t.Fatal("overflow accepted")
	}
}
