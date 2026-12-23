package relay

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/lcechunk"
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
	s := wiiUHostSession{linkedName: guest.Name, seat: SwitchSeat{Host: 1 << 44, Guest: guest.SwitchPID, Send: guest.OnGame}}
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
	if len(login) != 152 {
		t.Fatalf("Switch login length %d", len(login))
	}
	for i := 0; i < len(login); i++ {
		if _, err := walk.Next(login[:i], walk.Switch); err != walk.ErrShort {
			t.Fatalf("prefix %d: %v", i, err)
		}
	}
	raw := append(login, 0xe2, 0)
	p, err := walk.Next(raw, walk.Switch)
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

func TestLiveSwitchGreeting(t *testing.T) {
	const guest = uint64(1<<44 | 2)
	s := wiiUHostSession{linkedName: "Linked", seat: SwitchSeat{Guest: guest}}
	sent := 0
	s.client.Send = func([]byte) { sent++ }
	b := make([]byte, 857)
	b[0], b[1] = 0xfe, 1
	copy(b[137:], "Ignored")
	binary.LittleEndian.PutUint64(b[25:], 2)
	if s.guest(b) == nil {
		t.Fatal("wrong guest")
	}
	binary.LittleEndian.PutUint64(b[25:], guest)
	if s.guest(b[:856]) == nil {
		t.Fatal("short greeting")
	}
	b[1] = 2
	if s.guest(b) == nil {
		t.Fatal("multiple guests")
	}
	b[1] = 1
	if err := s.guest(b); err != nil || sent != 1 || s.client.Name != "Linked" {
		t.Fatal("paired greeting", err)
	}
}

func TestSwitchPreLoginFriendIdentity(t *testing.T) {
	const host = 0x1234bcde5678
	s := wiiUHostSession{asked: true, seat: SwitchSeat{Host: host}}
	raw := binary.BigEndian.AppendUint16([]byte{2}, walk.WiiU.NetVersion())
	raw = append(raw, 0, 1, 0, 'X', 0, 0, 0, 0, 0, 1)
	raw = append(raw, 9)
	raw = append(raw, make([]byte, 19+28)...)
	p, err := walk.Next(raw, walk.WiiU)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.toGuest(p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := walk.Next(out, walk.Switch)
	if err != nil || len(q.Raw) != 103 || len(q.UIDs) != 1 || q.UIDs[0] != 43 {
		t.Fatal("pre-login layout", err)
	}
	for k, c := range "00001234bcde5678" {
		if binary.BigEndian.Uint16(out[5+k*2:]) != uint16(c) {
			t.Fatal("missing host friend account")
		}
	}
	if binary.LittleEndian.Uint64(out[59:]) != host || out[67] != 1 {
		t.Fatal("host UID")
	}
}

func TestSwitchGuestExit(t *testing.T) {
	var sent []byte
	s := wiiUHostSession{}
	s.stats.InWorld = true
	s.client.Send = func(b []byte) { sent = append(sent, b[2:]...) }
	if err := s.stream(0, []byte{0xcd, 0, 0, 0, 0, 0xff, 0, 0}); err != nil || s.left {
		t.Fatal("partial disconnect", err)
	}
	if err := s.stream(0, []byte{0, 0, 0xe2, 0}); err != nil || !s.left || len(sent) != 10 || sent[0] != 0xcd || sent[5] != 0xff {
		t.Fatal("disconnect boundary", err)
	}
}

func TestSwitchGuestSound(t *testing.T) {
	sound := make([]byte, 34)
	copy(sound, []byte{0x3e, 0xb0, 0x02, 0})
	move := make([]byte, 26)
	move[0] = 0x0b
	var s wiiUHostSession
	if err := s.stream(0, sound); err == nil {
		t.Fatal("sound before spawn accepted")
	}
	s.stats.InWorld = true
	var sent [][]byte
	s.client.Send = func(b []byte) { sent = append(sent, b) }
	if err := s.stream(0, sound[:2]); err != nil || len(sent) != 0 {
		t.Fatalf("fragment: %v", err)
	}
	if err := s.stream(0, append(sound[2:], move...)); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || !bytes.Equal(sent[0], append([]byte{0, 1}, sound...)) || !bytes.Equal(sent[1], append([]byte{0, 1}, move...)) {
		t.Fatal("lost sound or following movement")
	}
}

func TestSwitchGuestInventory(t *testing.T) {
	// Empty carried stack, then a dirt stack. The close follows the ack.
	click := []byte{0x66, 0, 0, 36, 0, 0, 1, 0, 1, 0xff, 0xff}
	place := []byte{0x66, 0, 0, 37, 0, 0, 2, 0, 1, 0, 3, 1, 0, 0, 0xff, 0xff}
	ack := []byte{0x6a, 0, 0, 1, 1}
	confirm := []byte{0xdf, 0, 0, 1, 1}
	closePacket := []byte{0xe0, 0}
	var s wiiUHostSession
	var host, guest []byte
	s.client.Send = func(b []byte) { host = append(host, b[2:]...) }
	s.seat.Send = func(b []byte) { guest = append(guest, b[2:]...) }
	if s.stream(0, click) == nil || len(host) != 0 {
		t.Fatal("click before entry")
	}
	s.stats.Login, s.stats.InWorld = true, true
	send := func(ch int, packets ...[]byte) {
		for _, p := range packets {
			for _, v := range p {
				if err := s.stream(ch, []byte{v}); err != nil {
					t.Fatalf("%02x: %v", p[0], err)
				}
			}
		}
	}
	send(0, click)
	send(1, ack)
	send(0, place, confirm, closePacket)
	if !bytes.Equal(host, bytes.Join([][]byte{click, place, confirm, closePacket}, nil)) || !bytes.Equal(guest, ack) {
		t.Fatal("inventory actions changed")
	}
}

func TestSwitchRosterNames(t *testing.T) {
	var ff []byte
	s := wiiUHostSession{linkedName: "LinkedGuest", seat: SwitchSeat{Host: 1 << 45, Guest: 1 << 46, Send: func(b []byte) { ff = b }}}
	s.client.PID, s.client.HostPID = 92, 91
	s.client.Send = func([]byte) {}
	if err := s.guest(lce.SwitchHello(s.seat.Guest, "Untrusted")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 641)
	b[0] = 0xff
	binary.BigEndian.PutUint32(b[29:], 91)
	binary.BigEndian.PutUint32(b[109:], 92)
	copy(b[33:], "Host")
	if err := s.host(b); err != nil || len(ff) != 1793 {
		t.Fatal("missing roster", err)
	}
	for i, name := range []string{"Host", "LinkedGuest"} {
		row := ff[1+i*224 : 1+(i+1)*224]
		if switchName(row[40:56]) != name {
			t.Fatal("wrong narrow name")
		}
		for j, r := range name {
			if binary.LittleEndian.Uint32(row[76+j*4:]) != uint32(r) {
				t.Fatal("wrong wide name")
			}
		}
		if binary.LittleEndian.Uint32(row[76+len(name)*4:]) != 0 {
			t.Fatal("missing terminator")
		}
	}
	if ff[222] != 16 || ff[445] != 1 || binary.LittleEndian.Uint64(ff[257:]) != s.seat.Guest {
		t.Fatal("identity or flags changed")
	}
}

func TestWiiURejectUnsupportedTerrainBeforeSend(t *testing.T) {
	for name, raw := range map[string][]byte{
		"extended":  {0x35, 0, 0, 0, 0, 0x10, 0x12, 0, 0},
		"secondary": {0x35, 0, 0, 0, 0, 4, 0x20, 0, 0x94},
		"batch":     {0x34, 0, 0x10, 0, 0, 0xc0, 64, 1, 2},
		"trailing":  append(make([]byte, 19), 0, 1, 1, 2, 3, 4, 5, 6),
	} {
		t.Run(name, func(t *testing.T) {
			if name == "trailing" {
				raw[0] = 0x33
			}
			var s wiiUHostSession
			s.stats.Login = true
			s.seat.Send = func([]byte) { t.Fatal("incompatible block reached Switch") }
			if err := s.stream(2, raw); !errors.Is(err, ErrIncompatibleTerrain) {
				t.Fatalf("expected incompatible terrain, got %v", err)
			}
		})
	}
}

func TestWiiUTerrainAdmissionReplay(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set MC_CAPTURE_DIR for Wii U host replay")
	}
	stream, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch0002.bin"))
	if err != nil {
		t.Fatal(err)
	}
	packets, _, err := walk.Walk(stream, walk.WiiU)
	if err != nil {
		t.Fatal(err)
	}
	var s wiiUHostSession
	s.stats.Login = true
	accepted, rejected := 0, 0
	for _, p := range packets {
		if p.ID != 0x33 {
			continue
		}
		b := p.Raw
		if b[1] != 1 || b[12] != 15 || b[13] != 255 || b[14] != 15 {
			continue
		}
		end := 19 + int(binary.BigEndian.Uint32(b[15:])&0x3fffffff)
		layers, err := lcechunk.UnpackLayers(b[19:end])
		if err != nil {
			t.Fatal(err)
		}
		exact := end+2 == len(b)
		for i, v := range layers.Primary.Block {
			if v > 4095 || layers.Secondary[i] != 0 {
				exact = false
				break
			}
		}
		out, err := s.toGuest(p)
		if !exact {
			if !errors.Is(err, ErrIncompatibleTerrain) || out != nil {
				t.Fatalf("incompatible column returned %v", err)
			}
			rejected++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := lcechunk.SwitchColumn(out)
		if err != nil || *got != layers.Primary {
			t.Fatal("compatible column changed", err)
		}
		accepted++
	}
	if accepted+rejected == 0 {
		t.Fatal("no columns")
	}
	t.Logf("%d exact columns accepted, %d incompatible columns refused", accepted, rejected)
}
