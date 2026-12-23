package walk

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openpak/minecraft/internal/lcechunk"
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
	var host SwitchHost
	var spawn bool
	var reverse WiiUHostToSwitch
	for _, p := range packets {
		out, e := host.Convert(p)
		if e != nil {
			t.Fatal(e)
		}
		converted, tail, e := Walk(out, WiiU)
		if e != nil || len(tail) != 0 || len(converted) == 0 {
			t.Fatalf("id %x remaining %d/%d %v", p.ID, len(tail), len(out), e)
		}
		// Switch columns may use a shorter height. Compare their decoded
		// contents separately from the byte-exact channel 1 packets.
		if p.ID != 0x33 && p.ID != 0x34 {
			if len(converted) != 1 {
				t.Fatalf("expected a single packet for %x", p.ID)
			}
			w := converted[0]
			if p.ID == 1 {
				tail := p.Raw[len(p.Raw)-46:]
				copy(reverse.Settings[:], tail[25:31])
			}
			if len(w.UIDs) != len(p.UIDs) {
				t.Fatal("identity count changed")
			}
			for i, o := range w.UIDs {
				reverse.IDs.Pair(w.Raw[o:o+20], p.Raw[p.UIDs[i]:p.UIDs[i]+32])
			}
			back, err := reverse.Convert(w)
			if errors.Is(err, ErrUnknown) {
				t.Logf("no reverse layout for %x", p.ID)
				continue
			}
			if err != nil || !bytes.Equal(back, p.Raw) {
				t.Fatalf("reverse replay id %x: %v", p.ID, err)
			}
		}
		if p.ID == 0xd6 {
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
	// World settings from the two survival login captures, relative to the second UID.
	tail := raw[len(raw)-46:]
	tail[5], tail[10], tail[20], tail[23] = 1, 1, 1, 24
	tail[26], tail[30], tail[34], tail[35] = 192, 6, 128, 1
	p, err := Next(raw, Switch)
	if err != nil || len(p.Raw) != len(raw) {
		t.Fatal(err)
	}
	raw[p.UIDs[0]] = 1
	host := new(SwitchHost)
	out, err := host.Convert(p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := Next(out, WiiU)
	if err != nil || len(q.Raw) != len(out) || len(q.UIDs) != 2 || q.Raw[q.UIDs[0]] != 1 {
		t.Fatal("invalid converted login")
	}
	back, err := WiiUSurvivalLoginToSwitch(q, &host.IDs, [6]byte{0, 192, 0, 0, 0, 6})
	if err != nil || !bytes.Equal(back, raw) {
		t.Fatalf("login round trip: %v", err)
	}
	want := make([]byte, 44)
	want[5], want[10], want[20], want[23] = 1, 1, 1, 24
	want[28], want[29], want[43] = 128, 1, 63
	if !bytes.Equal(out[q.UIDs[1]+20:], want) {
		t.Fatal("survival settings differ from Wii U login")
	}
	out[len(out)-1] = 4
	if _, err := new(WiiUHostToSwitch).Convert(q); err == nil {
		t.Fatal("flat login accepted as normal survival")
	}
	flat := WiiUHostToSwitch{Superflat: true}
	if _, err := flat.Convert(q); err != nil {
		t.Fatal(err)
	}
	out[len(out)-1] = 64
	if _, err := WiiUSurvivalLoginToSwitch(q, &host.IDs, [6]byte{}); !errors.Is(err, ErrBad) {
		t.Fatal("unrepresentable sea level accepted")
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
	out, err := new(SwitchHost).Convert(ps[0])
	want := []byte{0x22, 0x80, 1, 0x80, 0, 0, 64, 0x7f, 0xff, 0xc0, 0x40, 1}
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("got %x, err %v", out, err)
	}
	if p, err := Next(out, WiiU); err != nil || len(p.Raw) != len(out) {
		t.Fatal("invalid Wii U teleport")
	}
	back, err := new(WiiUHostToSwitch).Convert(Packet{ID: 0x22, Raw: out})
	if err != nil || !bytes.Equal(back, raw) {
		t.Fatalf("teleport round trip: %v", err)
	}
	stream[13] = 0x80
	if _, err := new(SwitchHost).Convert(ps[0]); err == nil {
		t.Fatal("overflow accepted")
	}
}

func TestWiiUColumnsCapture(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set MC_CAPTURE_DIR for Wii U host replay")
	}
	stream, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch0002.bin"))
	if err != nil {
		t.Fatal(err)
	}
	count, layered, extended := 0, 0, 0
	packets, rest, err := Walk(stream, WiiU)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes of incomplete final packet", len(rest))
	for _, packet := range packets {
		if packet.ID != 0x33 {
			continue
		}
		p := packet.Raw
		end := 19 + int(binary.BigEndian.Uint32(p[15:])&0x3fffffff)
		if p[1] != 1 || p[12] != 15 || p[13] != 255 || p[14] != 15 {
			continue
		}
		out, err := WiiUTerrainToSwitch(packet)
		if errors.Is(err, lcechunk.ErrSwitchBlockRange) {
			extended++
			continue
		}
		if errors.Is(err, lcechunk.ErrLayeredTile) {
			layered++
			continue
		}
		if err != nil {
			t.Fatalf("column %d: %v", count, err)
		}
		got, err := lcechunk.SwitchColumn(out)
		if err != nil {
			t.Fatal(err)
		}
		want, err := lcechunk.Unpack(p[19:end])
		if err != nil || *got != *want {
			t.Fatalf("column %d changed: %v", count, err)
		}
		count++
	}
	if count == 0 {
		t.Fatal("no complete columns")
	}
	t.Logf("%d full columns preserved, %d layered and %d extended-ID columns explicitly refused", count, layered, extended)
}

func TestSwitchMetadata(t *testing.T) {
	var reverse WiiUHostToSwitch
	var host SwitchHost
	convert := func(raw []byte) Packet {
		t.Helper()
		original := bytes.Clone(raw)
		p, err := Next(raw, Switch)
		if err != nil || len(p.Raw) != len(raw) {
			t.Fatalf("bad test packet %x: %v", raw, err)
		}
		out, err := host.Convert(p)
		if err != nil || !bytes.Equal(raw, original) {
			t.Fatalf("conversion %x: %v", raw, err)
		}
		q, err := Next(out, WiiU)
		if err != nil || len(q.Raw) != len(out) {
			t.Fatalf("bad output %x: %v", out, err)
		}
		back, err := reverse.Convert(q)
		if err != nil || !bytes.Equal(back, original) {
			t.Fatalf("metadata round trip %x: %v", p.ID, err)
		}
		return q
	}
	check := func(p Packet, want []byte) {
		t.Helper()
		if p.Metadata == 0 || !bytes.Equal(p.Raw[p.Metadata:], want) {
			t.Fatalf("metadata %x want %x", p.Raw[p.Metadata:], want)
		}
	}
	// The string contains bytes that look like field indices and a terminator.
	fields := []byte{5, 6, 0, 6, 3, 0, 3, 6, 19, 255, 10, 2, 65, 160, 0, 0, 19, 0, 7, 255}
	want := []byte{5, 6, 0, 7, 3, 0, 3, 6, 19, 255, 11, 2, 65, 160, 0, 0, 21, 0, 7, 255}
	mob := append([]byte{0x18, 0, 145, 0, 0, 91}, make([]byte, 22)...)
	mob = append(mob, fields...)
	mob = append(mob, 255, 255)
	check(convert(mob), append(want, 255, 255))
	update := []byte{0x28, 145, 1, 1, 2, 3, 4, 19, 0, 8, 255}
	check(convert(update), []byte{21, 0, 8, 255})
	convert([]byte{0x1d, 1, 0, 0, 0, 145})
	check(convert(update), []byte{20, 0, 8, 255})
	player := make([]byte, 1+4+2+15+64+17)
	player[0] = 0x14
	check(convert(append(player, 19, 11, 0, 0, 255)), []byte{20, 11, 0, 0, 255})
	if _, err := switchMetadata([]byte{0, 254, 0, 1, 255}, 1, false); err == nil {
		t.Fatal("mapped a field to the terminator")
	}
}

func TestSwitchBlockUpdate(t *testing.T) {
	var host SwitchHost
	for _, tc := range []struct {
		x, y, z int64
		state   uint16
		packed  uint32
	}{
		{-98, 69, 388, 0x6a9, 0xe7915840},
		{-85, 66, 192, 0x6a2, 0xead08c00},
		{-512, 0, -512, 0, 0x80002000},
		{511, 255, 511, 0xffff, 0x7fffdff0},
	} {
		pos := uint64(tc.x)<<38 | uint64(tc.y)<<26 | uint64(tc.z)&0x3ffffff
		raw := binary.BigEndian.AppendUint64([]byte{0x35}, pos)
		raw = binary.BigEndian.AppendUint16(raw, tc.state)
		raw = append(raw, 0, 0, 0x90, 0xf8, 1, 2)
		ps, rest, err := Walk(raw, Switch)
		if err != nil || len(rest) != 0 || len(ps) != 2 || ps[1].ID != 0 {
			t.Fatalf("update lost alignment: %v", err)
		}
		out, err := host.Convert(ps[0])
		want := binary.BigEndian.AppendUint32([]byte{0x35}, tc.packed)
		want = binary.BigEndian.AppendUint16(want, tc.state)
		want = append(want, 0, 0)
		if err != nil || !bytes.Equal(out, want) {
			t.Fatalf("got %x want %x err %v", out, want, err)
		}
		q, err := Next(out, WiiU)
		if err != nil || len(q.Raw) != len(out) {
			t.Fatal("invalid Wii U update")
		}
		back, err := WiiUTerrainToSwitch(q)
		if tc.state > 0xfff {
			if !errors.Is(err, lcechunk.ErrSwitchBlockRange) {
				t.Fatal("accepted extended ID")
			}
			continue
		}
		if err != nil || !bytes.Equal(back, ps[0].Raw) {
			t.Fatalf("round trip: %x %v", back, err)
		}
	}
	for _, pos := range []uint64{512 << 38, 256 << 26, 512, 0x3fffdff} {
		b := binary.BigEndian.AppendUint64([]byte{0x35}, pos)
		if _, err := switchBlockUpdate(append(b, 0, 0, 0)); err == nil {
			t.Fatal("wrapped position")
		}
	}
}

func TestWiiUTerrainChanges(t *testing.T) {
	b := []byte{0x35, 0x7f, 0xff, 0xdf, 0xff, 0x0f, 0xff, 0, 0}
	p := Packet{ID: 0x35, Raw: b}
	out, err := WiiUTerrainToSwitch(p)
	if err != nil || !bytes.Equal(out, []byte{0x35, 0, 0, 0x7f, 0xc3, 0xfc, 0, 1, 0xff, 15, 255, 15}) {
		t.Fatalf("positive limit: %x %v", out, err)
	}
	b[8] = 1
	if _, err := WiiUTerrainToSwitch(p); !errors.Is(err, lcechunk.ErrSwitchBlockRange) {
		t.Fatal("discarded secondary block")
	}
	p.Raw = b[:8]
	if _, err := WiiUTerrainToSwitch(p); !errors.Is(err, ErrBad) {
		t.Fatal("accepted incomplete change")
	}
}

func TestWiiUBlockChangesCapture(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set MC_CAPTURE_DIR for Wii U replay")
	}
	data, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch0001.bin"))
	if err != nil {
		t.Fatal(err)
	}
	packets, _, err := Walk(data, WiiU)
	if err != nil {
		t.Fatal(err)
	}
	var host SwitchHost
	n := 0
	for _, p := range packets {
		if p.ID != 0x35 {
			continue
		}
		out, err := WiiUTerrainToSwitch(p)
		if err != nil {
			t.Fatal(err)
		}
		q, err := Next(out, Switch)
		if err != nil || len(q.Raw) != len(out) {
			t.Fatalf("invalid Switch change: %v", err)
		}
		back, err := host.Convert(q)
		if err != nil || !bytes.Equal(back, p.Raw) {
			t.Fatalf("round trip failed for change %d: %v", n, err)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no block changes")
	}
	t.Logf("%d changes round-tripped", n)
}

func TestSwitchChunkChanges(t *testing.T) {
	b := []byte{0x34, 0xff, 0xf5, 0, 24, 4, 0xe3, 0x80, 11, 8, 3, 0xd3, 0, 11, 2, 0xf3, 0, 11, 5, 0xe2, 0, 11, 4}
	for i := 1; i < len(b); i++ {
		if _, err := Next(b[:i], Switch); !errors.Is(err, ErrShort) {
			t.Fatalf("prefix %d: %v", i, err)
		}
	}
	ps, tail, err := Walk(append(bytes.Clone(b), 0xa5, 2, 0xef, 0xc0, 10, 0, 17), Switch)
	if err != nil || len(tail) != 0 || len(ps) != 2 || ps[1].ID != 0xa5 {
		t.Fatalf("lost next packet: %v", err)
	}
	host := new(SwitchHost)
	out, err := host.Convert(ps[0])
	if err != nil {
		t.Fatal(err)
	}
	changes, tail, err := Walk(out, WiiU)
	if err != nil || len(tail) != 0 || len(changes) != 4 {
		t.Fatalf("changes: %v", err)
	}
	for i, want := range [][3]int{{-162, 387, 0x83}, {-163, 387, 0x82}, {-161, 387, 0x85}, {-162, 386, 0x84}} {
		raw, err := WiiUTerrainToSwitch(changes[i])
		if err != nil {
			t.Fatal(err)
		}
		pos := binary.BigEndian.Uint64(raw[1:])
		if int64(pos)>>38 != int64(want[0]) || pos>>26&4095 != 11 || int64(pos<<38)>>38 != int64(want[1]) || int(binary.BigEndian.Uint16(raw[9:])) != want[2] {
			t.Fatalf("change %d: %x", i, raw)
		}
	}
	b[2] = 0xdf
	if _, err := host.Convert(Packet{ID: 0x34, Raw: b}); err == nil {
		t.Fatal("wrapped X")
	}
	b[7] = 0
	if _, err := Next(b, Switch); !errors.Is(err, ErrBad) {
		t.Fatal("reused absent ID")
	}
}

func TestSwitchChunkChangesWithoutData(t *testing.T) {
	b := []byte{0x34, 0xff, 0xf5, 0, 25, 0x83, 0xb5, 0x80, 62, 79, 0xa5, 0x80, 62, 8, 0xb6, 0, 62}
	for i := 1; i < len(b); i++ {
		if _, err := Next(b[:i], Switch); !errors.Is(err, ErrShort) {
			t.Fatalf("prefix %d: %v", i, err)
		}
	}
	ps, tail, err := Walk(append(bytes.Clone(b), 0x23, 0x4f, 0xbf), Switch)
	if err != nil || len(tail) != 0 || len(ps) != 2 || ps[1].ID != 0x23 {
		t.Fatalf("lost next packet: %v", err)
	}
	out, err := new(SwitchHost).Convert(ps[0])
	if err != nil || len(out) != 27 {
		t.Fatalf("bad expansion: %d bytes %v", len(out), err)
	}
	for i, state := range []uint16{79 << 4, 8 << 4, 8 << 4} {
		if raw := out[9*i:]; raw[0] != 0x35 || binary.BigEndian.Uint16(raw[5:]) != state {
			t.Fatalf("wrong state in change %d", i)
		}
	}
}

func TestWiiUHostPacketsCapture(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set MC_CAPTURE_DIR for Wii U host replay")
	}
	stream, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch0001.bin"))
	if err != nil {
		t.Fatal(err)
	}
	packets, _, err := Walk(stream, WiiU)
	if err != nil {
		t.Fatal(err)
	}
	var host SwitchHost
	reverse := WiiUHostToSwitch{Settings: [6]byte{0, 192, 0, 0, 0, 6}}
	again := WiiUHostToSwitch{Settings: reverse.Settings}
	unsupported := map[byte]int{}
	counts := map[byte]int{}
	for _, p := range packets {
		raw, err := reverse.Convert(p)
		if errors.Is(err, ErrUnknown) {
			unsupported[p.ID]++
			continue
		}
		if err != nil {
			t.Fatalf("id %x: %v", p.ID, err)
		}
		q, err := Next(raw, Switch)
		if err != nil || len(q.Raw) != len(raw) {
			t.Fatalf("invalid Switch packet %x: %v", p.ID, err)
		}
		back, err := host.Convert(q)
		if err != nil || p.ID != 0x33 && p.Metadata == 0 && !bytes.Equal(back, p.Raw) {
			t.Fatalf("round trip %x: %v", p.ID, err)
		}
		restored, err := Next(back, WiiU)
		if err != nil || len(restored.Raw) != len(back) {
			t.Fatalf("invalid restored packet %x: %v", p.ID, err)
		}
		twice, err := again.Convert(restored)
		if err != nil || !bytes.Equal(twice, raw) {
			t.Fatalf("unstable conversion %x: %v", p.ID, err)
		}
		counts[p.ID]++
	}
	t.Logf("converted %v unsupported %v", counts, unsupported)
	if counts[2] == 0 || counts[0xd6] == 0 || counts[1] == 0 || counts[0x17] == 0 || counts[0x22] == 0 {
		t.Fatal("missing login, object spawn or teleport")
	}
}

func TestWiiUMetadataProjection(t *testing.T) {
	data := []byte{0x18, 6, 6, 1, 7, 3, 0, 2, 6, 255, 20, 1, 128, 1, 21, 0, 5, 255, 255, 255}
	original := bytes.Clone(data)
	out, err := wiiUMetadata(data, 1, true)
	if err != nil || !bytes.Equal(out, []byte{0x18, 6, 3, 0, 2, 6, 255, 19, 0, 5, 255, 255, 255}) || !bytes.Equal(original, data) {
		t.Fatalf("animal fields: %x %v", out, err)
	}
	for _, bad := range [][]byte{{0x28, 6, 0, 1, 255}, {0x28, 20, 0, 0, 255}, {0x28, 7, 3, 0, 1, 1}} {
		if _, err := wiiUMetadata(bad, 1, true); err == nil {
			t.Fatal("accepted malformed or unsupported metadata")
		}
	}
	if _, err := new(WiiUHostToSwitch).Convert(Packet{ID: 0xf8, Raw: []byte{0xf8}}); !errors.Is(err, ErrUnknown) {
		t.Fatal("unknown packet accepted")
	}
}

func TestWiiUBatchToSwitch(t *testing.T) {
	// Observed water updates. The first entry sets both the ID and Y,
	// the remaining two change only the data nibble and local X/Z.
	b := []byte{0x34, 0, 0x3f, 0xf0, 8, 0xca, 2, 0x31, 0x11, 1, 0x21, 2, 0x20}
	host := new(WiiUHostToSwitch)
	for i := 1; i < len(b); i++ {
		if _, err := Next(b[:i], WiiU); !errors.Is(err, ErrShort) {
			t.Fatalf("prefix %d: %v", i, err)
		}
	}
	p, err := Next(append(bytes.Clone(b), 0x23, 1, 2), WiiU)
	if err != nil || len(p.Raw) != len(b) {
		t.Fatal("lost batch boundary")
	}
	out, err := host.Convert(p)
	want := []byte{0x34, 0xff, 0xfc, 0, 8, 3, 0x31, 0x80, 17, 8, 10, 0x21, 0x80, 17, 8, 1, 0x20, 0x80, 17, 8, 2}
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("batch %x %v", out, err)
	}
	large := []byte{0x34, 0x0f, 0xf0, 0, 0, 0xca, 2, 0x31, 0x11}
	large = append(large, bytes.Repeat([]byte{1, 0x21}, 254)...)
	out, err = host.Convert(Packet{ID: 0x34, Raw: large})
	if err != nil {
		t.Fatal(err)
	}
	parts, rest, err := Walk(out, Switch)
	if err != nil || len(rest) != 0 || len(parts) != 3 {
		t.Fatal("failed to split 255 changes")
	}
	for i, n := range []byte{127, 127, 1} {
		if parts[i].Raw[5] != n || parts[i].Raw[8] != 17 || parts[i].Raw[9] != 8 {
			t.Fatal("lost carried state at split")
		}
	}
	for _, raw := range [][]byte{
		{0x34, 0, 0x10, 0, 0, 0xc0, 64, 1, 2},
		{0x34, 0, 0x10, 0, 0, 0xc0, 128, 128, 128, 32, 1, 2},
		{0x34, 0x10, 0x10, 0, 0, 0, 0},
	} {
		if out, err := host.Convert(Packet{ID: 0x34, Raw: raw}); err == nil || out != nil {
			t.Fatal("lossy or malformed batch accepted")
		}
	}
}

func TestWiiULayeredCapture(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set MC_CAPTURE_DIR for Wii U host replay")
	}
	stream, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch0002.bin"))
	if err != nil {
		t.Fatal(err)
	}
	packets, _, err := Walk(stream, WiiU)
	if err != nil {
		t.Fatal(err)
	}
	columns, layered, secondary, extended := 0, 0, 0, 0
	for _, p := range packets {
		if p.ID != 0x33 || p.Raw[1] != 1 || p.Raw[12] != 15 || p.Raw[13] != 255 || p.Raw[14] != 15 {
			continue
		}
		end := 19 + int(binary.BigEndian.Uint32(p.Raw[15:])&0x3fffffff)
		c, err := lcechunk.UnpackLayers(p.Raw[19:end])
		if err != nil {
			t.Fatalf("column %d: %v", columns, err)
		}
		back, err := lcechunk.UnpackLayers(c.Pack())
		if err != nil || *back != *c {
			t.Fatalf("column %d lost states: %v", columns, err)
		}
		active, high := false, false
		for i, v := range c.Secondary {
			if v != 0 {
				active = true
				secondary++
			}
			if c.Primary.Block[i] > 4095 {
				high = true
			}
		}
		_, err = WiiUTerrainToSwitch(p)
		if active {
			layered++
			if !errors.Is(err, lcechunk.ErrLayeredTile) {
				t.Fatal("lost layer guard", err)
			}
		} else if high {
			if !errors.Is(err, lcechunk.ErrSwitchBlockRange) {
				t.Fatal("lost range guard", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if high {
			extended++
		}
		columns++
	}
	if columns == 0 {
		t.Fatal("no columns")
	}
	t.Logf("%d columns round-tripped, %d layered, %d secondary states, %d with extended IDs including layered columns", columns, layered, secondary, extended)
}

// Both native horse spawns leave a gap before the final byte, string,
// integer and item. On Wii U only, an extra integer precedes that gap.
func TestSwitchHorseMetadata(t *testing.T) {
	var host SwitchHost
	var reverse WiiUHostToSwitch
	spawn := func(coords int, fields []byte) []byte {
		b := append([]byte{0x18, 0, 45, 0, 0, 100}, make([]byte, coords+10)...)
		b = append(b, fields...)
		return append(b, 255, 255, 255)
	}
	sw := spawn(12, []byte{16, 6, 1, 17, 6, 0, 18, 1, 1, 20, 0, 7, 21, 3, 0, 1, 'A', 22, 1, 2, 23, 4, 255, 255})
	wu := spawn(6, []byte{17, 6, 1, 18, 6, 0, 19, 1, 1, 22, 0, 7, 23, 3, 0, 1, 'A', 24, 1, 2, 25, 4, 255, 255})
	native := spawn(6, []byte{17, 6, 1, 18, 6, 0, 19, 1, 1, 20, 1, 0, 22, 0, 7, 23, 3, 0, 1, 'A', 24, 1, 2, 25, 4, 255, 255})
	check := func(raw []byte, d Dialect, want []byte) {
		t.Helper()
		p, err := Next(raw, d)
		if err != nil || len(p.Raw) != len(raw) {
			t.Fatalf("parse %v: %v", d, err)
		}
		var out []byte
		if d == Switch {
			out, err = host.Convert(p)
		} else {
			out, err = reverse.Convert(p)
		}
		if err != nil || !bytes.Equal(out, want) {
			t.Fatalf("from %v: %x want %x (%v)", d, out, want, err)
		}
	}
	check(sw, Switch, wu)
	check(native, WiiU, sw)
	update := []byte{0x28, 45, 0, 0, 0, 0, 21, 3, 0, 1, 'B', 255}
	other := bytes.Clone(update)
	other[6] = 23
	check(update, Switch, other)
	check(other, WiiU, update)
}

func TestSwitchTimeAnnouncements(t *testing.T) {
	for _, tc := range []struct {
		sw, wu []byte
		mapped bool
	}{
		{[]byte{3, 0, 93, 0, 0, 1, 0, 232, 7}, []byte{3, 0, 99, 0, 0, 1, 0, 232, 7}, true},
		{[]byte{3, 0, 93, 0, 0, 1, 0, 176, 109}, []byte{3, 0, 99, 0, 0, 1, 0, 176, 109}, true},
		// No time argument, a different template, or an extra string.
		{[]byte{3, 0, 93, 0, 0, 0, 0}, []byte{3, 0, 99, 0, 0, 0, 0}, false},
		{[]byte{3, 0, 92, 0, 0, 1, 0, 232, 7}, []byte{3, 0, 98, 0, 0, 1, 0, 232, 7}, false},
		{[]byte{3, 0, 93, 0, 0, 1, 1, 0, 0, 232, 7}, []byte{3, 0, 99, 0, 0, 1, 1, 0, 0, 232, 7}, false},
	} {
		for _, d := range []Dialect{Switch, WiiU} {
			src, want, convert := tc.sw, tc.wu, (&SwitchHost{}).Convert
			if d == WiiU {
				src, want, convert = tc.wu, tc.sw, (&WiiUHostToSwitch{}).Convert
			}
			if !tc.mapped {
				want = src
			}
			in := bytes.Clone(src)
			pkts, rest, err := Walk(in, d)
			if err != nil || len(rest) != 0 || len(pkts) != 1 {
				t.Fatalf("parse %x: %v", src, err)
			}
			got, err := convert(pkts[0])
			if err != nil || !bytes.Equal(got, want) || !bytes.Equal(in, src) {
				t.Errorf("%x got %x want %x err %v", src, got, want, err)
			}
		}
	}
}
