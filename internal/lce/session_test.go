package lce

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/javamc"
	"github.com/openpak/minecraft/internal/lcechunk"
	"github.com/openpak/minecraft/internal/pia5"
)

// fakeJavaServer is a minimal in-process Java 1.8.9 server (protocol 47) that completes offline login, sends JoinGame +
// PosAndLook + an initial chunk column, records every serverbound play packet, and turns Digging action 2 (finish dig) into a
// clientbound BlockChange (0x23) setting that block to air.
type fakeJavaServer struct {
	ln   net.Listener
	got  chan javaPkt
	done chan struct{}
}

type javaPkt struct {
	id   int
	data []byte
}

func startFakeJava(t *testing.T, spawnX, spawnY, spawnZ float64, initChunkCX, initChunkCZ int, blockX, blockY, blockZ int, blockVal uint16) *fakeJavaServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeJavaServer{ln: ln, got: make(chan javaPkt, 64), done: make(chan struct{})}
	go func() {
		defer close(f.done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		s := newServerConn(conn)
		_, _, err = s.Read() // handshake
		if err != nil {
			return
		}
		_, _, err = s.Read() // login start
		if err != nil {
			return
		}
		// Login Success (0x02): uuid + username
		var ls []byte
		ls = javamc.AppendString(ls, "00000000-0000-0000-0000-000000000001")
		ls = javamc.AppendString(ls, "WiiUTest")
		s.Write(0x02, ls)
		// Join Game (0x01)
		s.Write(javamc.JoinGame, make([]byte, 16))
		// Initial chunk column (0x21 ChunkData) with section blockY>>4 containing blockVal at (blockX, blockY, blockZ)
		secY := blockY >> 4
		var cd []byte
		blocks := make([]byte, 4096*2)
		idx := ((blockY&15)*16+(blockZ&15))*16 + (blockX & 15)
		binary.LittleEndian.PutUint16(blocks[idx*2:], blockVal)
		cd = append(cd, blocks...)
		cd = append(cd, bytes.Repeat([]byte{0}, 2048)...)    // block light
		cd = append(cd, bytes.Repeat([]byte{0xff}, 2048)...) // sky light
		cd = append(cd, bytes.Repeat([]byte{1}, 256)...)     // biomes
		var cp []byte
		cp = binary.BigEndian.AppendUint32(cp, uint32(int32(initChunkCX)))
		cp = binary.BigEndian.AppendUint32(cp, uint32(int32(initChunkCZ)))
		cp = append(cp, 1) // ground-up
		cp = binary.BigEndian.AppendUint16(cp, uint16(1<<secY))
		cp = javamc.AppendVarInt(cp, len(cd))
		cp = append(cp, cd...)
		s.Write(javamc.ChunkData, cp)
		// PosAndLook (0x08): x, y, z, yaw, pitch, flags
		var pl []byte
		pl = binary.BigEndian.AppendUint64(pl, math.Float64bits(spawnX))
		pl = binary.BigEndian.AppendUint64(pl, math.Float64bits(spawnY))
		pl = binary.BigEndian.AppendUint64(pl, math.Float64bits(spawnZ))
		pl = binary.BigEndian.AppendUint32(pl, 0)
		pl = binary.BigEndian.AppendUint32(pl, 0)
		pl = append(pl, 0)
		s.Write(javamc.PosAndLook, pl)

		for {
			id, data, err := s.Read()
			if err != nil {
				return
			}
			f.got <- javaPkt{id: id, data: append([]byte(nil), data...)}
			// On finish digging (0x07 status 2), send BlockChange (0x23) setting block to air (0).
			if id == 0x07 && len(data) == 10 && data[0] == 2 {
				bc := append([]byte(nil), data[1:9]...)
				bc = javamc.AppendVarInt(bc, 0) // air
				s.Write(javamc.BlockChange, bc)
			}
		}
	}()
	return f
}

// newServerConn wraps a server-side net.Conn using a dummy Client struct via javamc's uncompressed Read/Write framing.
type serverConn struct {
	conn net.Conn
}

func newServerConn(c net.Conn) *serverConn { return &serverConn{conn: c} }

func (s *serverConn) Read() (int, []byte, error) {
	var v uint32
	for i := 0; i < 5; i++ {
		var b [1]byte
		if _, err := s.conn.Read(b[:]); err != nil {
			return 0, nil, err
		}
		v |= uint32(b[0]&0x7f) << (7 * i)
		if b[0]&0x80 == 0 {
			break
		}
	}
	buf := make([]byte, int(int32(v)))
	for off := 0; off < len(buf); {
		n, err := s.conn.Read(buf[off:])
		if err != nil {
			return 0, nil, err
		}
		off += n
	}
	id, k, err := javamc.ReadVarInt(buf)
	if err != nil {
		return 0, nil, err
	}
	return id, buf[k:], nil
}

func (s *serverConn) Write(id int, payload []byte) error {
	body := append(javamc.AppendVarInt(nil, id), payload...)
	out := append(javamc.AppendVarInt(nil, len(body)), body...)
	_, err := s.conn.Write(out)
	return err
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRealCaptureClientPacketsAndDigging replays the real Wii U console's packets from cap-20261110T2105Z (0x0c, 0x0d, 0x0e,
// 0xe0, 0xe5, 0xe9, plus multi-packet 87+0d, 0e+0b, 0e+e9+e9) through lce.Session into a fake Java 1.8.9 server and verifies
// both the serverbound Java translation and the chunk update back to the Wii U after finish-digging.
func TestRealCaptureClientPacketsAndDigging(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSyntheticTemplates(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINECRAFT_LCE_TMPL_DIR", dir)
	// Real capture block (236, 71, 141) sits in chunk (14, 8), initially stone (block id 1, state 1<<4).
	srv := startFakeJava(t, 237.07, 71.0, 142.85, 14, 8, 236, 71, 141, 1<<4)
	defer srv.ln.Close()

	cipher, err := pia5.NewCipher(bytes.Repeat([]byte{7}, 32), 3)
	if err != nil {
		t.Fatal(err)
	}
	var chunkMsgs [][]byte
	chunkCh := make(chan []byte, 16)
	var asm []byte
	host := pia5.NewHost(cipher, netip.MustParseAddrPort("127.0.0.1:22960"), 2000000001, func(_ netip.AddrPort, _ pia5.Header, _ [8]byte, msgs []pia5.Message) {
		for _, m := range msgs {
			if m.Proto != pia5.ProtoReliable {
				continue
			}
			r, ok := pia5.ParseReliable(m.Payload)
			if !ok || r.Flags&1 == 0 {
				continue
			}
			asm = append(asm, r.Payload...)
			if r.Flags&2 != 0 {
				msg := asm
				asm = nil
				if len(msg) > 25 && msg[0] == 0 && msg[1] == chChunks && msg[2] == 0x33 {
					chunkMsgs = append(chunkMsgs, msg)
					select {
					case chunkCh <- msg:
					default:
					}
				}
			}
		}
	})
	var logs bytes.Buffer
	var sess *Session
	host.NewPeer = func(p *pia5.Peer) {
		sess = NewSession(Config{
			JavaAddr:     srv.ln.Addr().String(),
			HostName:     "OpenPak",
			ViewDistance: 4,
			Log:          slog.New(slog.NewTextHandler(&logs, nil)),
		}, p, 2000000001)
	}
	// Trigger peer creation with a harmless keepalive.
	host.HandleMessages(netip.MustParseAddrPort("127.0.0.1:5230"), pia5.Header{}, []pia5.Message{
		{Flags: 1, Proto: pia5.ProtoKeepAlive},
	})
	defer sess.Close("test done")

	// 1. FE hello, E8 pre-login, 01 login (real capture bytes).
	hello := make([]byte, 257)
	hello[0] = 0xFE
	copy(hello[85:], "WiiUTest")
	sess.onGame(hello)
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "e80881000800570069006900550054006500730074")...))
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "010000013c0008005700690069005500540065007300740000000000000000000000000000ffffffffffffffff00000059f88584d88c11f1bf4c372149539a13d0ad1c5859f88584d88c11f1bf4c372149539a13d55555ff00000000000100000000000000000000000000000000000000000000800100000000000000000000ffffffff")...))

	nextJava := func(wantID int) []byte {
		t.Helper()
		for {
			select {
			case p := <-srv.got:
				if p.id == 0x15 { // Client Settings from JoinGame
					continue
				}
				if p.id != wantID {
					t.Fatalf("java got packet %#x, want %#x", p.id, wantID)
				}
				return p.data
			case <-time.After(3 * time.Second):
				t.Fatalf("timed out waiting for java packet %#x", wantID)
			}
		}
	}

	// Wait until session is ready (received PosAndLook & initial chunk).
	var firstChunk []byte
	select {
	case firstChunk = <-chunkCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial chunk")
	}
	c0, err := lcechunk.Unpack(firstChunk[21 : 21+int(binary.BigEndian.Uint32(firstChunk[17:21])&0x3fffffff)])
	if err != nil {
		t.Fatal(err)
	}
	if got := c0.Block[lcechunk.Idx(236&15, 71, 141&15)]; got != 1<<4 {
		t.Fatalf("initial block at (236,71,141) = %#x, want stone 0x10", got)
	}

	// 2. Multi-packet 87 + 0D (real capture t=1.203s) -> Java 0x06 Position.
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "87010d406cf0000000000040514000000000004062500000000000000000000000000000")...))
	d := nextJava(0x06)
	r := javamc.NewReader(d)
	if r.Double() != 231.5 || r.Double() != 69.0 || r.Double() != 146.5 || r.Float() != 0 || r.Float() != 0 || r.Bool() {
		t.Fatalf("bad 87+0D translation")
	}

	time.Sleep(55 * time.Millisecond)

	// 3. 0C Rot (real capture t=7.563s) -> Java 0x05 Look.
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0c4280d6fe3fa3b06901")...))
	d = nextJava(0x05)
	r = javamc.NewReader(d)
	yaw, pitch, ground := r.Float(), r.Float(), r.Bool()
	if math.Abs(float64(yaw)-64.41991) > 1e-3 || math.Abs(float64(pitch)-1.27882) > 1e-3 || !ground {
		t.Fatalf("bad 0C Look: yaw=%v pitch=%v ground=%v", yaw, pitch, ground)
	}

	// 4. 0E (drop item, action=4) + 0B (Pos) concatenated (real capture t=12.854s, len 44).
	time.Sleep(55 * time.Millisecond)
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0e00000004000000000000000000000000000b406ce281a83c87bc4051400000000000406237de884615db01")...))
	d = nextJava(0x07)
	if d[0] != 4 || binary.BigEndian.Uint64(d[1:9]) != 0 || d[9] != 0 {
		t.Fatalf("bad 0E drop item: %x", d)
	}
	d = nextJava(0x04)
	r = javamc.NewReader(d)
	x, y, z, ground := r.Double(), r.Double(), r.Double(), r.Bool()
	if math.Abs(x-231.0783) > 1e-3 || y != 69.0 || math.Abs(z-145.7459) > 1e-3 || !ground {
		t.Fatalf("bad 0B Move: pos=(%v,%v,%v) ground=%v", x, y, z, ground)
	}

	// 5. E0 ContainerClose (real capture t=40.007s) -> Java 0x0D CloseWindow.
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "e000")...))
	d = nextJava(0x0D)
	if len(d) != 1 || d[0] != 0 {
		t.Fatalf("bad E0 CloseWindow: %x", d)
	}

	// 6. E5 SetCarriedItem (real capture t=95.217s, t=96.579s) -> Java 0x09 HeldItem.
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "e50001")...))
	d = nextJava(0x09)
	if binary.BigEndian.Uint16(d) != 1 {
		t.Fatalf("bad E5 HeldItem: %x", d)
	}
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "e50000")...))
	d = nextJava(0x09)
	if binary.BigEndian.Uint16(d) != 0 {
		t.Fatalf("bad E5 HeldItem 0: %x", d)
	}

	// 7. Throttled 0C Rot right before 0E+E9+E9 (real capture t=97.391s, len 22):
	//    The throttled look update must flush as 0x06 Position before 0x07 Digging!
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0c428d33243fa3b06901")...))
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0e0000000000003b011c00008d0300000000e900e900")...))
	nextJava(0x06) // flushed pos+rot before digging
	d = nextJava(0x07)
	r = javamc.NewReader(d)
	st := r.Byte()
	bx, by, bz := r.Position()
	face := r.Byte()
	if st != 0 || bx != 236 || by != 71 || bz != 141 || face != 3 {
		t.Fatalf("bad 0E start dig: st=%d pos=(%d,%d,%d) face=%d", st, bx, by, bz, face)
	}
	nextJava(0x0A) // first E9 swing
	nextJava(0x0A) // second E9 swing

	// 8. Standalone E9 Swing (t=97.449s) + 0E abort dig (t=97.481s).
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "e900")...))
	nextJava(0x0A)
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0e0000000100003b011c00008d0000000000")...))
	d = nextJava(0x07)
	r = javamc.NewReader(d)
	st = r.Byte()
	bx, by, bz = r.Position()
	face = r.Byte()
	if st != 1 || bx != 236 || by != 71 || bz != 141 || face != 0 {
		t.Fatalf("bad 0E abort dig: st=%d pos=(%d,%d,%d) face=%d", st, bx, by, bz, face)
	}

	// 9. Action 6 (off-hand swap) is silently ignored (not in Java 1.8.9), followed by 0A MovePlayer (onGround=true).
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0e00000006000000000000000000000000000a01")...))
	d = nextJava(0x03)
	if len(d) != 1 || d[0] != 1 {
		t.Fatalf("bad 0A OnGround: %x", d)
	}

	// 10. Finish digging (action 2) at (236, 71, 141) -> fake Java sends BlockChange to air -> Wii U receives updated 0x33 chunk!
	sess.onGame(append([]byte{0, chPackets}, mustHex(t, "0e0000000200003b011c00008d0300000000")...))
	d = nextJava(0x07)
	if d[0] != 2 {
		t.Fatalf("bad 0E finish dig: %x", d)
	}
	var updatedChunk []byte
	select {
	case updatedChunk = <-chunkCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for updated chunk after finish dig")
	}
	c1, err := lcechunk.Unpack(updatedChunk[21 : 21+int(binary.BigEndian.Uint32(updatedChunk[17:21])&0x3fffffff)])
	if err != nil {
		t.Fatal(err)
	}
	if got := c1.Block[lcechunk.Idx(236&15, 71, 141&15)]; got != 0 {
		t.Fatalf("updated block at (236,71,141) = %#x, want air 0", got)
	}

	if bytes.Contains(logs.Bytes(), []byte("unhandled")) || bytes.Contains(logs.Bytes(), []byte("walk failed")) {
		t.Fatalf("unexpected unhandled/walk error in logs:\n%s", logs.String())
	}
}
