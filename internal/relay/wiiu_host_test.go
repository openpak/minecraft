package relay

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
)

func TestSwitchSeatEligibility(t *testing.T) {
	b := make([]byte, 212)
	b[0], b[1], b[195] = 8, 0x81, 0x89
	g := Gathering{Open: true, Max: 8, OwnerPID: 91, HostPID: 91, Participants: []uint64{91}, Buffer: hex.EncodeToString(b)}
	if !g.acceptsSeat(91, false) || g.acceptsSeat(92, false) {
		t.Fatal("wrong seat owner")
	}
	for _, change := range []func(*Gathering){
		func(g *Gathering) { g.Open = false }, func(g *Gathering) { g.Max = 1 }, func(g *Gathering) { g.OwnerPID = 92 },
		func(g *Gathering) { g.Participants = []uint64{91, 93} }, func(g *Gathering) { g.Buffer = "" }, func(g *Gathering) { b[195] = 0x8f; g.Buffer = hex.EncodeToString(b) },
	} {
		bad := g
		change(&bad)
		if bad.acceptsSeat(91, false) {
			t.Fatal("accepted unavailable seat")
		}
	}
}

func TestWiiUHostCaptureToSwitch(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set MC_CAPTURE_DIR for Wii U host replay")
	}
	stream, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch0001.bin"))
	if err != nil {
		t.Fatal(err)
	}
	var replies [][]byte
	guest := &lce.Client{Name: "Guest", SwitchPID: 1 << 45, Send: func(b []byte) { replies = append(replies, b) }}
	s := wiiUHostSession{seat: SwitchSeat{Host: 1 << 44, Guest: guest.SwitchPID, Send: guest.OnGame}}
	s.world.Settings = [6]byte{0, 192, 0, 0, 0, 6}
	var sent []byte
	s.client.PID, s.client.HostPID = 92, 91
	s.client.Send = func(b []byte) {
		if len(b) > 2 && b[0] == 0 {
			sent = append(sent, b[2])
		}
	}
	if err := s.guest(guest.Hello()); err != nil {
		t.Fatal(err)
	}
	roster := lce.Tmpl("hello_ff.bin")
	binary.BigEndian.PutUint32(roster[29:], 91)
	if s.host(roster) == nil {
		t.Fatal("accepted mismatched roster")
	}
	binary.BigEndian.PutUint32(roster[109:], 92)
	copy(roster[33:], "Host")
	if err := s.host(roster); err != nil {
		t.Fatal(err)
	}
	drain := func() {
		for _, reply := range replies {
			for _, v := range reply[2:] {
				if err := s.guest([]byte{0, 1, v}); err != nil {
					t.Fatal(err)
				}
			}
		}
		replies = nil
	}
	drain()
	packets, rest, err := walk.Walk(stream, walk.WiiU)
	if err != nil || len(rest) != 0 {
		t.Fatal("incomplete capture")
	}
	for _, p := range packets {
		for off := 0; off < len(p.Raw); off += 97 {
			err = s.host(append([]byte{0, 1}, p.Raw[off:min(off+97, len(p.Raw))]...))
			if err != nil {
				break
			}
		}
		if err != nil {
			break
		}
		drain()
	}
	st := guest.Stats()
	if err != nil || st.Packets != len(packets) || !st.HostHello || !st.PreLogin || !st.Login || !st.InWorld || st.StreamError != nil || s.stats.Chunks == 0 {
		t.Fatalf("guest packets %d spawn %t chunks %d error %v", st.Packets, st.InWorld, s.stats.Chunks, err)
	}
	if len(sent) < 5 || sent[0] != 0xe8 || sent[1] != 0xe2 || sent[2] != 1 || sent[3] != 0x87 || sent[4] != 0x0d {
		t.Fatalf("guest replies %x", sent)
	}
	t.Logf("spawned and processed %d packets", st.Packets)
}

func TestSwitchGuestLoginBoundary(t *testing.T) {
	login := lce.SwitchLogin(1<<45, "Guest")
	for i := 0; i < len(login); i++ {
		if _, err := walk.NextGuest(login[:i], walk.Switch); err != walk.ErrShort {
			t.Fatalf("prefix %d: %v", i, err)
		}
	}
	raw := append(login, 0xe2, 0)
	p, err := walk.NextGuest(raw, walk.Switch)
	if err != nil || len(p.Raw) != len(login) || len(p.UIDs) != 2 {
		t.Fatal("login consumed the following keepalive")
	}
	var s wiiUHostSession
	if _, err := s.toHost(p); err == nil {
		t.Fatal("accepted login before prelogin")
	}
	if err := s.guest([]byte{0xfe}); err == nil {
		t.Fatal("short hello accepted")
	}
	if err := s.stream(1, make([]byte, 1<<20+1)); err == nil {
		t.Fatal("oversized fragment accepted")
	}
}

func TestSwitchFlatSeat(t *testing.T) {
	b := make([]byte, 212)
	b[0], b[1] = 8, 0x81
	g := Gathering{Open: true, Max: 8, OwnerPID: 91, HostPID: 91, Participants: []uint64{91}}
	for _, flag := range []byte{0xc9, 0x88} {
		b[195] = flag
		g.Buffer = hex.EncodeToString(b)
		if !g.acceptsSeat(91, true) || g.acceptsSeat(91, false) {
			t.Fatal("flat selection mismatch")
		}
	}
	b[1] = 0
	g.Buffer = hex.EncodeToString(b)
	if g.acceptsSeat(91, true) {
		t.Fatal("wrong Wii U version accepted")
	}
}
