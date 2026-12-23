package relay

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/pia5"
)

func TestSwitchPair(t *testing.T) {
	const game = "switch:72:92"
	r := new(SwitchRouter)
	if r.Prepare(game, 91, 92) != nil || r.Prepare(game, 91, 93) == nil || r.Prepare("switch:0:92", 91, 92) == nil {
		t.Fatal("unexpected pairing decision")
	}
	var out []byte
	s := switchSession{station: &pia5.Joiner{HostPID: 1 << 45, PID: 1 << 48}, host: 91, pid: 92, hostName: "LinkedHost", name: "Guest", hello: make([]byte, 641), send: func(b []byte) { out = b }}
	roster := make([]byte, 1793)
	roster[0] = 0xff
	if s.fromHost(roster) == nil {
		t.Fatal("accepted wrong roster")
	}
	binary.LittleEndian.PutUint64(roster[17:], s.station.HostPID)
	binary.LittleEndian.PutUint64(roster[241:], s.station.PID)
	copy(roster[41:], "Host")
	if s.fromHost(roster) != nil || len(out) != 641 || binary.BigEndian.Uint32(out[109:]) != 92 || switchName(out[33:55]) != "LinkedHost" || string(out[55:65]) != "\x00H\x00o\x00s\x00t\x00\x00" || out[77] != 0 || switchName(out[113:135]) != "Guest" {
		t.Fatal("Wii U roster mismatch")
	}
}

func TestSwitchPacketHistory(t *testing.T) {
	var s switchSession
	read := func(ch int, b ...byte) {
		t.Helper()
		if _, err := s.read(ch, b, walk.Switch); err != nil {
			t.Fatal(err)
		}
	}
	read(2, 0x10, 0)
	read(1, 0x10, 0)
	for range 11 {
		read(1, 0x20, 0, 1, 2, 3, 4)
	}
	read(1, 0x23, 0x81)
	_, err := s.read(1, []byte{1, 2, 0xf8, 1, 2, 3}, walk.Switch)
	if !errors.Is(err, walk.ErrUnknown) || !strings.Contains(err.Error(), "previous="+strings.Repeat("20/6,", 11)+"23/4 fragment=6 remaining=4)") {
		t.Fatalf("unexpected packet history: %v", err)
	}
	if got := s.history[2].String(); got != "10/2" {
		t.Fatalf("channel histories mixed: %q", got)
	}
}

func TestSwitchHostPreLogin(t *testing.T) {
	var out []byte
	s := switchSession{greeted: true, hostName: "Host", send: func(b []byte) { out = b }}
	s.hostUID[0] = 42
	b := []byte{0, 1, 2, 7, 128, 0, 16}
	for range 16 {
		b = append(b, 0, 'a')
	}
	b = append(b, 5, 0, 0, 0, 7, 1)
	b = append(b, make([]byte, 32+28)...)
	b[len(b)-60] = 1
	b[len(b)-1] = 9
	if err := s.fromHost(b); err != nil {
		t.Fatal(err)
	}
	p, err := walk.Next(out[2:], walk.WiiU)
	if err != nil || len(p.Raw) != len(out)-2 || len(p.UIDs) != 1 || p.UIDs[0] != 19 || string(p.Raw[5:13]) != "\x00H\x00o\x00s\x00t" || p.Raw[19] != 42 || p.Raw[13] != 5 || out[len(out)-1] != 9 {
		t.Fatalf("invalid host pre-login: %v", err)
	}
}
