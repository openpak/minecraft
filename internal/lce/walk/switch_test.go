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
	// World settings from the two survival login captures, relative to the second UID.
	tail := raw[len(raw)-46:]
	tail[5], tail[10], tail[20], tail[23] = 1, 1, 1, 24
	tail[26], tail[30], tail[34], tail[35] = 192, 6, 128, 1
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
	want := make([]byte, 44)
	want[5], want[10], want[20], want[23] = 1, 1, 1, 24
	want[28], want[29], want[43] = 128, 1, 63
	if !bytes.Equal(out[q.UIDs[1]+20:], want) {
		t.Fatal("survival settings differ from Wii U login")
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
		out, err := lcechunk.WiiUToSwitch(p)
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
