package walk

import (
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
