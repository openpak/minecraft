package javamc

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"testing"
)

func TestVarInt(t *testing.T) {
	for _, v := range []int{0, 1, 127, 128, 300, 25565, 1 << 21, -1} {
		got, n, err := ReadVarInt(AppendVarInt(nil, v))
		if err != nil || got != v || n == 0 {
			t.Fatalf("%d -> %d %v", v, got, err)
		}
	}
}

func TestColumns(t *testing.T) {
	// one section (index 4) in a ground-up column with sky light
	var d []byte
	for i := 0; i < 4096; i++ {
		d = binary.LittleEndian.AppendUint16(d, uint16(i%256)<<4|3)
	}
	d = append(d, bytes.Repeat([]byte{0x12}, 2048)...)
	d = append(d, bytes.Repeat([]byte{0xff}, 2048)...)
	d = append(d, bytes.Repeat([]byte{7}, 256)...)
	p := binary.BigEndian.AppendUint32(nil, 0xfffffffe)
	p = binary.BigEndian.AppendUint32(p, 5)
	p = append(p, 1)
	p = binary.BigEndian.AppendUint16(p, 1<<4)
	p = AppendVarInt(p, len(d))
	p = append(p, d...)
	cols, err := Columns(ChunkData, p, true)
	if err != nil || len(cols) != 1 {
		t.Fatal(err)
	}
	c := cols[0]
	if c.X != -2 || c.Z != 5 || len(c.Sections) != 1 || c.Sections[0].Y != 4 || c.Sections[0].Blocks[257] != uint16(1)<<4|3 || c.Sections[0].SkyLight[9] != 0xff || c.Biomes[3] != 7 {
		t.Fatalf("bad column %+v", c)
	}
}

// A fake server: handshake, login, compression on, one Keep Alive.
func TestLoginAndCompression(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() {
		conn, _ := ln.Accept()
		s := &Client{conn: conn, r: newBuf(conn), threshold: -1}
		s.Read() // handshake
		s.Read() // login start
		s.Write(0x03, AppendVarInt(nil, 16))
		s.threshold = 16
		s.Write(0x02, append(AppendString(AppendString(nil, "uuid-1"), "Bot"), 0))
		s.Write(KeepAlive, AppendVarInt(nil, 77))
		s.Read()
	}()
	c, err := Dial(ln.Addr().String(), "Bot")
	if err != nil {
		t.Fatal(err)
	}
	id, data, err := c.Read()
	if err != nil || id != KeepAlive {
		t.Fatalf("%d %v", id, err)
	}
	if v, _, _ := ReadVarInt(data); v != 77 {
		t.Fatalf("token %d", v)
	}
	c.KeepAlive(77)
}

func TestPackPosition(t *testing.T) {
	if got := PackPosition(236, 71, 141); got != 0x00003b011c00008d {
		t.Fatalf("capture block pos: got %#016x, want 0x00003b011c00008d", got)
	}
	for _, tc := range [][3]int{{0, 0, 0}, {236, 71, 141}, {-1, -1, -1}, {-12345, 255, 67890}} {
		b := binary.BigEndian.AppendUint64(nil, PackPosition(tc[0], tc[1], tc[2]))
		x, y, z := NewReader(b).Position()
		if x != tc[0] || y != tc[1] || z != tc[2] {
			t.Fatalf("round-trip %v -> (%d,%d,%d)", tc, x, y, z)
		}
	}
}

func TestServerboundPlayPackets(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	cli := &Client{conn: c1, r: newBuf(c1), threshold: -1}
	srv := &Client{conn: c2, r: newBuf(c2), threshold: -1}

	go func() {
		cli.OnGround(true)
		cli.Move(1.5, 64.0, -2.5, true)
		cli.Look(90.5, -15.25, false)
		cli.Position(10.0, 70.0, 20.0, 45.0, 10.0, true)
		cli.Digging(0, PackPosition(236, 71, 141), 3)
		cli.HeldItem(4)
		cli.Swing()
		cli.CloseWindow(0)
	}()

	check := func(wantID int, fn func(r *Reader)) {
		t.Helper()
		id, data, err := srv.Read()
		if err != nil {
			t.Fatal(err)
		}
		if id != wantID {
			t.Fatalf("packet id %#x, want %#x", id, wantID)
		}
		r := NewReader(data)
		fn(r)
		if r.Err() != nil || r.Left() != 0 {
			t.Fatalf("packet %#x: err=%v left=%d", wantID, r.Err(), r.Left())
		}
	}
	check(0x03, func(r *Reader) {
		if !r.Bool() {
			t.Fatal("onGround false")
		}
	})
	check(0x04, func(r *Reader) {
		if r.Double() != 1.5 || r.Double() != 64.0 || r.Double() != -2.5 || !r.Bool() {
			t.Fatal("bad Move")
		}
	})
	check(0x05, func(r *Reader) {
		if r.Float() != 90.5 || r.Float() != -15.25 || r.Bool() {
			t.Fatal("bad Look")
		}
	})
	check(0x06, func(r *Reader) {
		if r.Double() != 10.0 || r.Double() != 70.0 || r.Double() != 20.0 || r.Float() != 45.0 || r.Float() != 10.0 || !r.Bool() {
			t.Fatal("bad Position")
		}
	})
	check(0x07, func(r *Reader) {
		st := r.Byte()
		x, y, z := r.Position()
		face := r.Byte()
		if st != 0 || x != 236 || y != 71 || z != 141 || face != 3 {
			t.Fatalf("bad Digging: st=%d pos=(%d,%d,%d) face=%d", st, x, y, z, face)
		}
	})
	check(0x09, func(r *Reader) {
		if int16(r.UShort()) != 4 {
			t.Fatal("bad HeldItem")
		}
	})
	check(0x0A, func(r *Reader) {})
	check(0x0D, func(r *Reader) {
		if r.Byte() != 0 {
			t.Fatal("bad CloseWindow")
		}
	})
}

// TestLiveServer joins a real 1.8.9 server (MC_JAVA_ADDR) and decodes what it sends until a few chunks have arrived.
func TestLiveServer(t *testing.T) {
	addr := os.Getenv("MC_JAVA_ADDR")
	if addr == "" {
		t.Skip("MC_JAVA_ADDR not set")
	}
	c, err := Dial(addr, "Probe")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var pos, chunks int
	for chunks < 20 {
		id, data, err := c.Read()
		if err != nil {
			t.Fatal(err)
		}
		switch id {
		case KeepAlive:
			v, _, _ := ReadVarInt(data)
			c.KeepAlive(v)
		case JoinGame:
			c.Settings(4)
		case PosAndLook:
			r := NewReader(data)
			t.Logf("position %.1f %.1f %.1f", r.Double(), r.Double(), r.Double())
			pos++
		case ChunkData, ChunkBulk:
			cols, err := Columns(id, data, true)
			if err != nil {
				t.Fatalf("columns: %v", err)
			}
			chunks += len(cols)
		}
	}
	if pos == 0 {
		t.Fatal("no position packet")
	}
	t.Logf("%d chunks decoded", chunks)
}
