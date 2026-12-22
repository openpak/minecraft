package relay

import (
	"encoding/binary"
	"testing"

	"github.com/openpak/minecraft/internal/pia5"
)

func TestSwitchPair(t *testing.T) {
	const game = "switch:72:92"
	r := new(SwitchRouter)
	if r.Prepare(game, 91, 92) != nil || r.Prepare(game, 91, 93) == nil || r.Prepare("switch:0:92", 91, 92) == nil {
		t.Fatal("unexpected pairing decision")
	}
	var out []byte
	s := switchSession{station: &pia5.Joiner{HostPID: 1 << 45, PID: 1 << 48}, host: 91, pid: 92, name: "Guest", hello: make([]byte, 641), send: func(b []byte) { out = b }}
	roster := make([]byte, 1793)
	roster[0] = 0xff
	if s.fromHost(roster) == nil {
		t.Fatal("accepted wrong roster")
	}
	binary.LittleEndian.PutUint64(roster[17:], s.station.HostPID)
	binary.LittleEndian.PutUint64(roster[241:], s.station.PID)
	copy(roster[41:], "Host")
	if s.fromHost(roster) != nil || len(out) != 641 || binary.BigEndian.Uint32(out[109:]) != 92 || switchName(out[33:57]) != "Host" {
		t.Fatal("Wii U roster mismatch")
	}
}
