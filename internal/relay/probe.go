package relay

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/openpak/minecraft/internal/javamc"
	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/lcechunk"
	"github.com/openpak/minecraft/internal/pia5"
)

const chTick = 3 // the capture's tick channel

// ProbeResult is what a probe joiner saw.
type ProbeResult struct {
	Messages, Chunks int
	Kinds            []string
	Bedrock          bool // the first decoded chunk has bedrock on its bottom layer
	Exercised        bool // sent PIA 0x08 keepalive + LCE 87/0D/0C/0E/E0/E5/E9 after world sync
}

// Probe joins as a console would (the capture's joiner messages) and counts what the host sends: the join order of
// docs/provenance.md G3 and chunks that decode. It is the test of the whole stack without a console.
func Probe(ctx context.Context, host netip.AddrPort, gathering uint32, hostPID uint32, key []byte, pid uint32, name string, wantChunks int, wait time.Duration) (ProbeResult, error) {
	var res ProbeResult
	cipher, err := pia5.NewCipher(key, gathering)
	if err != nil {
		return res, err
	}
	jc, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return res, err
	}
	self := netip.AddrPortFrom(host.Addr(), uint16(jc.LocalAddr().(*net.UDPAddr).Port))
	if host.Addr().IsLoopback() {
		self = netip.MustParseAddrPort(fmt.Sprintf("127.0.0.1:%d", jc.LocalAddr().(*net.UDPAddr).Port))
	}
	var mu sync.Mutex
	var got [][]byte
	j := &pia5.Joiner{Conn: jc, Host: host, Cipher: cipher, PID: uint64(pid), HostPID: uint64(hostPID), Self: self, Joined: make(chan struct{})}
	j.OnGame = func(b []byte) {
		mu.Lock()
		got = append(got, b)
		mu.Unlock()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go j.Run(ctx)
	select {
	case <-j.Joined:
	case <-time.After(15 * time.Second):
		return res, fmt.Errorf("the mesh did not come up (no station handshake answer)")
	case <-ctx.Done():
		return res, ctx.Err()
	}
	cli := &lce.Client{Name: name, PID: pid, HostPID: hostPID}
	j.SendGame(cli.Hello())
	j.SendGame(append([]byte{0, 1}, cli.PreLogin()...))
	j.SendGame(append([]byte{0, 1}, cli.LoginPacket()...))
	go func() { // a console sends tick messages all the time; the service drops a joiner that is silent for 30 s
		for ctx.Err() == nil {
			time.Sleep(5 * time.Second)
			j.SendGame([]byte{0, chTick})
		}
	}()
	exercised := false
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		mu.Lock()
		n := 0
		var ch1 []byte
		for _, m := range got {
			if len(m) > 25 && m[0] == 0 && m[1] == 2 && m[2] == 0x33 {
				n++
			}
			if len(m) > 2 && m[0] == 0 && m[1] == 1 {
				ch1 = append(ch1, m[2:]...)
			}
		}
		mu.Unlock()
		if !exercised && n > 0 {
			exercised = true
			sx, sy, sz := extractSpawn(ch1)
			exercisePlayPackets(j, sx, sy, sz)
		}
		if n >= wantChunks && exercised {
			break
		}
	}
	res.Exercised = exercised
	mu.Lock()
	defer mu.Unlock()
	res.Messages = len(got)
	for _, m := range got {
		switch {
		case m[0] == 0xFF:
			res.Kinds = append(res.Kinds, "FF hello")
		case len(m) > 2 && m[0] == 0 && m[1] == 1 && m[2] == 2:
			res.Kinds = append(res.Kinds, "pre-login reply")
		case len(m) == 195:
			res.Kinds = append(res.Kinds, "login response")
		case len(m) > 25 && m[0] == 0 && m[1] == 2 && m[2] == 0x33:
			res.Chunks++
			if !res.Bedrock {
				size := int(binary.BigEndian.Uint32(m[17:21]) & 0x3fffffff)
				if 21+size <= len(m) {
					if c, err := lcechunk.Unpack(m[21 : 21+size]); err == nil && c.Block[lcechunk.Idx(3, 0, 3)]>>4 == 7 {
						res.Bedrock = true
					}
				}
			}
		}
	}
	return res, nil
}

// extractSpawn finds the ClientboundPlayerPosition (0xD6) coordinates inside the reassembled channel-1 host stream.
func extractSpawn(ch1 []byte) (float64, float64, float64) {
	pkts, _, _ := walk.Walk(ch1, walk.WiiU)
	for _, p := range pkts {
		if p.ID == 0xD6 && len(p.Raw) >= 25 {
			return math.Float64frombits(binary.BigEndian.Uint64(p.Raw[1:])),
				math.Float64frombits(binary.BigEndian.Uint64(p.Raw[9:])),
				math.Float64frombits(binary.BigEndian.Uint64(p.Raw[17:]))
		}
	}
	return 0, 64, 0
}

// exercisePlayPackets sends the real-console packets captured in 2026-11-10 (PIA 0x08 keepalive, 87+0D, 0C, E5, E0, 0E start
// + E9 swing + 0E abort so the live world is not modified).
func exercisePlayPackets(j *pia5.Joiner, x, y, z float64) {
	j.SendKeepAlive()

	// 87 AcceptTeleportation (1) + 0D PosRot at spawn.
	m := []byte{0, 1, 0x87, 0x01, 0x0D}
	m = binary.BigEndian.AppendUint64(m, math.Float64bits(x))
	m = binary.BigEndian.AppendUint64(m, math.Float64bits(y))
	m = binary.BigEndian.AppendUint64(m, math.Float64bits(z))
	m = binary.BigEndian.AppendUint32(m, math.Float32bits(45.0))
	m = binary.BigEndian.AppendUint32(m, math.Float32bits(5.0))
	m = append(m, 1)
	j.SendGame(m)

	// 0C Rot.
	rot := []byte{0, 1, 0x0C}
	rot = binary.BigEndian.AppendUint32(rot, math.Float32bits(90.0))
	rot = binary.BigEndian.AppendUint32(rot, math.Float32bits(0.0))
	rot = append(rot, 1)
	j.SendGame(rot)

	// E5 SetCarriedItem (slot 1 then back to 0) and E0 ContainerClose (0).
	j.SendGame([]byte{0, 1, 0xE5, 0x00, 0x01})
	j.SendGame([]byte{0, 1, 0xE5, 0x00, 0x00})
	j.SendGame([]byte{0, 1, 0xE0, 0x00})

	// 0E Start digging + E9 Swing + 0E Abort digging (non-destructive) at the block under spawn.
	bx, by, bz := int(math.Floor(x)), int(math.Floor(y))-1, int(math.Floor(z))
	pos := javamc.PackPosition(bx, by, bz)
	dig := []byte{0, 1, 0x0E, 0, 0, 0, 0} // action 0 = start dig
	dig = binary.BigEndian.AppendUint64(dig, pos)
	dig = append(dig, 1, 0, 0, 0, 0) // face 1 (+Y), useTime 0
	dig = append(dig, 0xE9, 0x00)    // concatenated Swing (main hand)
	j.SendGame(dig)

	abort := []byte{0, 1, 0x0E, 0, 0, 0, 1} // action 1 = abort dig
	abort = binary.BigEndian.AppendUint64(abort, pos)
	abort = append(abort, 0, 0, 0, 0, 0) // face 0, useTime 0
	j.SendGame(abort)
}
