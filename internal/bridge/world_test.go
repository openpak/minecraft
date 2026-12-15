package bridge

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/binary"
	"io"
	"strings"
	"testing"

	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/lcechunk"
	"github.com/openpak/minecraft/internal/ps3p2p"
)

func synthPS3Chunk(t *testing.T, cx, cz int) []byte {
	t.Helper()
	col := &lcechunk.Column{}
	for x := 0; x < lcechunk.W; x++ {
		for z := 0; z < lcechunk.W; z++ {
			col.Block[lcechunk.Idx(x, 0, z)] = 7 << 4
			col.SkyLight[lcechunk.Idx(x, 255, z)] = 15
		}
	}
	wz := lcechunk.Pack(col)
	zr, err := zlib.NewReader(bytes.NewReader(wz))
	if err != nil {
		t.Fatal(err)
	}
	rle, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	var fl bytes.Buffer
	fw, err := flate.NewWriter(&fl, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(rle)
	_ = fw.Close()
	ps3Data := binary.BigEndian.AppendUint32(nil, uint32(len(rle)))
	ps3Data = append(ps3Data, fl.Bytes()...)

	b := []byte{0x33, 1}
	b = binary.BigEndian.AppendUint32(b, uint32(int32(cx*16)))
	b = append(b, 0, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(int32(cz*16)))
	b = append(b, 15, 255, 15)
	b = binary.BigEndian.AppendUint32(b, uint32(len(ps3Data)))
	b = append(b, ps3Data...)
	return append(b, 0, 0)
}

func appendPS3Msg(dst []byte, kind uint16, p []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(p)))
	dst = binary.BigEndian.AppendUint16(dst, kind)
	return append(dst, p...)
}

func worldMessages(t *testing.T) []ps3p2p.Rx {
	t.Helper()
	setTime := make([]byte, 17)
	setTime[0] = 0x04
	chunk0 := synthPS3Chunk(t, 0, 0)
	chunk1 := synthPS3Chunk(t, 1, 0)
	var raw []byte
	raw = appendPS3Msg(raw, ps3p2p.KindPlain, setTime)
	raw = appendPS3Msg(raw, ps3p2p.KindAcked, chunk0)
	raw = appendPS3Msg(raw, ps3p2p.KindPlain, append(append([]byte(nil), setTime...), chunk1...))
	msgs, rest, err := ps3p2p.Split(raw)
	if err != nil || len(rest) != 0 {
		t.Fatalf("split: %d bytes left, %v", len(rest), err)
	}
	return msgs
}

func worldGame(t *testing.T) []byte {
	var game []byte
	for _, m := range worldMessages(t) {
		if m.Kind == ps3p2p.KindPlain || m.Kind == ps3p2p.KindAcked {
			game = append(game, m.P...)
		}
	}
	return game
}

func TestWorldStreamWalks(t *testing.T) {
	game := worldGame(t)
	pkts, rest, err := walk.Walk(game, walk.PS3)
	if err != nil || len(rest) != 0 {
		t.Fatalf("walk stopped %d bytes before the end: %v", len(rest), err)
	}
	chunks := 0
	for i, p := range pkts {
		if walk.Name(p.ID) == "unknown" {
			t.Fatalf("packet %d: id %#02x has no name", i, p.ID)
		}
		if p.ID != 0x33 {
			continue
		}
		out := walk.Translate(p, walk.PS3, walk.WiiU, &walk.UIDMap{})
		if bytes.Equal(out, p.Raw) {
			t.Fatalf("chunk %d was not converted", chunks)
		}
		z := out[19 : 19+int(binary.BigEndian.Uint32(out[15:])&0x3fffffff)]
		zr, err := zlib.NewReader(bytes.NewReader(z))
		if err != nil {
			t.Fatalf("chunk %d: %v", chunks, err)
		}
		got, err := io.ReadAll(zr)
		if err != nil || len(got) != int(binary.BigEndian.Uint32(p.Raw[19:])) {
			t.Fatalf("chunk %d: %d bytes, %v", chunks, len(got), err)
		}
		if _, err := lcechunk.Unpack(z); err != nil && !strings.Contains(err.Error(), "unsupported tile mode") {
			t.Fatalf("chunk %d: %v", chunks, err)
		}
		if again, _, err := walk.Walk(out, walk.WiiU); err != nil || len(again) != 1 || len(again[0].Raw) != len(out) {
			t.Fatalf("chunk %d does not walk as one Wii U packet: %v", chunks, err)
		}
		chunks++
	}
	if len(pkts) != 4 || chunks != 2 {
		t.Errorf("%d packets, %d chunks", len(pkts), chunks)
	}
}

func TestWorldRelay(t *testing.T) {
	var got [][]byte
	s := NewSession("ps3:test", 1, 2, "PS3Test", nil, nil, func() {})
	if _, err := s.Attach(func(m []byte) { got = append(got, append([]byte(nil), m...)) }, func() {}); err != nil {
		t.Fatal(err)
	}
	game := worldGame(t)
	for _, m := range worldMessages(t) {
		if m.Kind != ps3p2p.KindPlain && m.Kind != ps3p2p.KindAcked {
			continue
		}
		s.OnPS3(m.P)
		if pk, _, _ := walk.Walk(s.pbuf, walk.PS3); len(pk) != 0 {
			t.Fatalf("%d whole packets held back after a message", len(pk))
		}
	}
	if s.Ended() {
		t.Fatal("session ended")
	}
	if len(s.pbuf) != 0 {
		t.Fatalf("%d bytes held at the end", len(s.pbuf))
	}
	var ch [4][]byte
	for _, m := range got {
		if len(m) < 2 || m[0] != 0 || len(m) > 2+wiiuPiece {
			t.Fatalf("bad message to the Wii U: %d bytes, head %x", len(m), m[:min(len(m), 4)])
		}
		ch[m[1]] = append(ch[m[1]], m[2:]...)
	}
	var want1, want2 []byte
	pkts, _, _ := walk.Walk(game, walk.PS3)
	for _, p := range pkts {
		tr := walk.Translate(p, walk.PS3, walk.WiiU, &s.uids)
		if p.ID == 0x33 {
			want2 = append(want2, tr...)
		} else {
			want1 = append(want1, tr...)
		}
	}
	if !bytes.Equal(ch[1], want1) || !bytes.Equal(ch[2], want2) || len(ch[3]) != 0 {
		t.Errorf("channels differ: ch1 %d/%d bytes, ch2 %d/%d bytes", len(ch[1]), len(want1), len(ch[2]), len(want2))
	}
	for c, b := range [][]byte{ch[1], ch[2]} {
		if _, rest, err := walk.Walk(b, walk.WiiU); err != nil || len(rest) != 0 {
			t.Errorf("channel %d does not walk as Wii U: %d bytes left, %v", c+1, len(rest), err)
		}
	}
}
