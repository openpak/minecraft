package lce

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openpak/minecraft/internal/lce/walk"
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func useClientTemplates(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := WriteSyntheticTemplates(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINECRAFT_LCE_TMPL_DIR", dir)
}

func TestClientSyntheticHandshake(t *testing.T) {
	useClientTemplates(t)

	var sent [][]byte
	c := &Client{Name: "TestUser", PID: 1663490424, HostPID: 0x5d949b50, Send: func(m []byte) { sent = append(sent, m) }}
	fe := c.Hello()
	if len(fe) != 257 || fe[0] != 0xFE || !bytes.Equal(fe[5:21], c.uid16()) || ascii(fe[85:109]) != "TestUser" || binary.BigEndian.Uint32(fe[237:]) != c.HostPID || binary.BigEndian.Uint32(fe[253:]) != c.HostPID {
		t.Fatalf("bad FE hello: len=%d", len(fe))
	}
	c.OnGame(tmpl("hello_ff.bin"))
	if got := hex.EncodeToString(last(sent)); got != "0001e80881000800540065007300740055007300650072" {
		t.Fatalf("pre-login %s", got)
	}
	c.OnGame(append(unhex("00010000000000"), tmpl("prelogin.bin")...))
	pkt := last(sent)
	if len(pkt) < 5 || pkt[0] != 0 || pkt[1] != chPackets || pkt[2] != 0x01 {
		t.Fatalf("unexpected login packet header %x", pkt[:min(8, len(pkt))])
	}
	p, err := walk.Next(pkt[2:], walk.WiiU)
	if err != nil || len(p.UIDs) != 2 {
		t.Fatalf("login walk err=%v uids=%d", err, len(p.UIDs))
	}
	for _, o := range p.UIDs {
		if !bytes.Equal(pkt[2+o:2+o+16], c.uid16()) {
			t.Fatalf("uid slot at %d not patched", o)
		}
	}
	resp := tmpl("login.bin")
	c.OnGame(append([]byte{0, 1}, resp[:60]...))
	c.OnGame(append(append([]byte{0, 1}, resp[60:]...), unhex("d6c061b000000000004052400000000000407028000000000001000000000000000001")...))
	if got := hex.EncodeToString(last(sent)); got != "000187010dc061b0000000000040524000000000004070280000000000000000000000000000" {
		t.Fatalf("teleport answer %s stats %+v", got, c.Stats())
	}
	st := c.Stats()
	if !st.HostHello || !st.PreLogin || !st.Login || !st.InWorld || st.EntityID != 237 || st.X != -141.5 || st.Y != 73 || st.Z != 258.5 {
		t.Fatalf("stats %+v", st)
	}
	if got := hex.EncodeToString(keepAlive(0)) + hex.EncodeToString(position(st.X, st.Y, st.Z, true)); got != "e200"+"0bc061b000000000004052400000000000407028000000000001" {
		t.Fatalf("idle packets %s", got)
	}
}

func last(b [][]byte) []byte { return b[len(b)-1] }

func TestClientRecordedHostStream(t *testing.T) {
	dir := os.Getenv("MC_CAPTURE_DIR")
	if dir == "" {
		t.Skip("MC_CAPTURE_DIR not set")
	}
	useClientTemplates(t)
	var sent []byte
	c := &Client{Name: "WiiTest", PID: 1358756791, HostPID: 0x5d949b50, Send: func(b []byte) {
		if len(b) < 3 || b[0] != 0 || b[1] != chPackets {
			t.Fatal("invalid outgoing frame")
		}
		sent = append(sent, b[2])
	}}
	hello, err := os.ReadFile(filepath.Join(dir, "game_h2j_chhello-ff.bin"))
	if err != nil {
		t.Fatal(err)
	}
	c.OnGame(hello)
	for _, ch := range []byte{1, 2} {
		b, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch000"+string('0'+ch)+".bin"))
		if err != nil {
			t.Fatal(err)
		}
		idx, err := os.ReadFile(filepath.Join(dir, "game_h2j_ch000"+string('0'+ch)+".idx"))
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(strings.TrimSpace(string(idx)), "\n") {
			var tm float64
			var o, n int
			if _, err := fmt.Sscan(l, &tm, &o, &n); err != nil || o < 0 || n <= 0 || o > len(b)-n {
				t.Fatalf("invalid channel %d index row %q", ch, l)
			}
			c.OnGame(append([]byte{0, ch}, b[o:o+n]...))
		}
	}
	st := c.Stats()
	t.Logf("packets=%d chunks=%d", st.Packets, st.Chunks)
	if !st.HostHello || !st.PreLogin || !st.Login || !st.InWorld || st.Chunks != 400 || !bytes.HasPrefix(sent, []byte{0xe8, 0x01, 0x87}) || c.walkErr != nil {
		t.Fatalf("incomplete host replay: packets=%d chunks=%d sent=%x walk=%v", st.Packets, st.Chunks, sent, c.walkErr)
	}
}

func TestClientReportsStoppedStream(t *testing.T) {
	c := new(Client)
	c.OnGame([]byte{0, chPackets, 0, 0, 0})
	if c.Stats().StreamError != nil {
		t.Fatal("partial keepalive stopped stream")
	}
	c.OnGame([]byte{0, chPackets, 0, 0, 0x38})
	st := c.Stats()
	if st.StreamError == nil || st.Packets != 1 {
		t.Fatalf("missing error after valid packet: %+v", st)
	}
	c.OnGame([]byte{0, chPackets, 0, 0, 0, 0, 0})
	if next := c.Stats(); next.StreamError == nil || next.Packets != 1 {
		t.Fatal("cleared stream error")
	}
}
