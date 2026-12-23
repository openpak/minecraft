package relay

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/bridge"
	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/pia5"
	"github.com/openpak/minecraft/internal/ps3join"
)

type noopBridge struct{}

func (noopBridge) Prepare(string, uint32, uint32) error { return nil }
func (noopBridge) Attach(string, uint32, uint32, func([]byte), func()) (func([]byte), error) {
	return func([]byte) {}, nil
}

// TestNewPeerConcurrentWithHousekeepingAndLegs exercises concurrent non-bridged peer creation (via ProbeJoiner -> newPeer)
// alongside housekeeping() and Legs() to ensure l.peers is properly synchronized under -race.
func TestNewPeerConcurrentWithHousekeepingAndLegs(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	srv := netip.MustParseAddrPort(conn.LocalAddr().String())
	r := &Relay{Conn: conn, Public: srv, LegTTL: 50 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	key := bytes.Repeat([]byte{0x11}, 32)
	if _, err := r.Register(ctx, LegSpec{Gathering: 101, HostPID: 1001, SessionKey: hex.EncodeToString(key)}); err != nil {
		t.Fatal(err)
	}
	go r.housekeeping(ctx)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			addr := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(40000+i))
			_ = r.ProbeJoiner(101, addr)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 80; i++ {
			_ = r.Legs()
			r.sweep()
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Wait()

	// Clean up spawned lce.Sessions outside r.mu (Close invokes cfg.Left which locks r.mu).
	var sessions []interface{ Close(string) }
	r.mu.Lock()
	for _, l := range r.legs {
		for _, pe := range l.peers {
			if pe.sess != nil {
				sessions = append(sessions, pe.sess)
			}
		}
	}
	r.mu.Unlock()
	for _, s := range sessions {
		s.Close("test done")
	}
}

// TestBridgedPeerSpoofedPIDHijackRejected verifies that a second peer spoofing a live joiner's PIA PID cannot hijack
// or disconnect the live bridge.Session, and an unregistered PID is also rejected.
func TestBridgedPeerSpoofedPIDHijackRejected(t *testing.T) {
	nm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := `{"online_id":"SwitchTest","country":"gb","domain":"gb.gb.np.playstation.net","ticket":"YS10aWNrZXQ=","comm":"NPWR05636_00","passphrase":"` + strings.Repeat("ab", 128) + `"}`
		w.Write([]byte(out))
	}))
	defer nm.Close()

	const hostPID, victimPID, otherPID, gathering = 1630024257, 1570020199, 1570099999, 44
	var mu sync.Mutex
	var hostGot [][]byte
	fakePS3 := func(ctx context.Context, cfg ps3join.Config) (ps3join.Progress, error) {
		uid := ps3join.PlayerUID(cfg.OnlineID, 0, [6]byte{0, 0x1f, 0xa7, 0x0f, 0, 1}, 1)
		host := ps3join.PlayerUID("PS3Test", 0, [6]byte{0, 0x1f, 0xa7, 0x32, 0xaa, 0x1a}, 3)
		env := ps3join.GameEnv{
			Name: cfg.OnlineID, UID: uid, Host: host, Small: 1,
			Logf:  cfg.Rec.Logf,
			Leave: func(string) {},
			Write: func(b []byte) {
				mu.Lock()
				hostGot = append(hostGot, bytes.Clone(b))
				mu.Unlock()
			},
		}
		layer := cfg.NewGame(env)
		layer.Start()
		<-ctx.Done()
		return ps3join.Progress{}, nil
	}
	port := freeUDP(t)
	mgr := &bridge.Manager{Config: bridge.Config{
		Matching: nm.URL, Key: "k", Comm: "NPWR05636_00",
		BindIP: "127.0.0.1", PublicIP: "127.0.0.1", PortLo: port, PortHi: port,
		TraceDir:    t.TempDir(),
		ResolveWiiU: func(_ context.Context, pid uint32) (string, error) { return "acct-joiner", nil },
		Game: func(id string) (directory.Game, bool) {
			return directory.Game{ID: id, Platform: "ps3", HostAcct: "acct-host", Settings: directory.Settings{HostName: "PS3Test"}}, id == "ps3:room"
		},
		Run: fakePS3,
	}}

	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	srv := netip.MustParseAddrPort(conn.LocalAddr().String())
	r := &Relay{Conn: conn, Public: srv, Bridge: mgr}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Serve(ctx)

	key := bytes.Repeat([]byte{0x22}, 32)
	spec := LegSpec{Gathering: gathering, HostPID: hostPID, JoinerPID: victimPID, SessionKey: hex.EncodeToString(key), Game: "ps3:room"}
	if _, err := r.Register(ctx, spec); err != nil {
		t.Fatal(err)
	}

	cipher, _ := pia5.NewCipher(key, gathering)

	// 1. Legitimate victim connects and sends a channel-3 tick to trigger Attach.
	vc, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	defer vc.Close()
	vSelf := netip.MustParseAddrPort(vc.LocalAddr().String())
	victim := &pia5.Joiner{Conn: vc, Host: srv, Cipher: cipher, PID: victimPID, HostPID: hostPID, Self: vSelf, Joined: make(chan struct{})}
	go victim.Run(ctx)
	select {
	case <-victim.Joined:
	case <-time.After(10 * time.Second):
		t.Fatal("victim PIA session did not come up")
	}
	victim.SendGame([]byte{0x00, 0x03}) // channel 3 tick -> attaches victim

	// Wait until victim is marked attached on the leg.
	deadline := time.Now().Add(5 * time.Second)
	attached := false
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for _, l := range r.legs {
			if pe := l.peers[vSelf]; pe != nil && pe.attached {
				attached = true
			}
		}
		r.mu.Unlock()
		if attached {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !attached {
		t.Fatal("victim peer never became attached")
	}

	// 2. Attacker connects from a different address spoofing victimPID and tries to send a disconnect (0xFF).
	ac, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	defer ac.Close()
	aSelf := netip.MustParseAddrPort(ac.LocalAddr().String())
	attacker := &pia5.Joiner{Conn: ac, Host: srv, Cipher: cipher, PID: victimPID, HostPID: hostPID, Self: aSelf, Joined: make(chan struct{})}
	go attacker.Run(ctx)
	select {
	case <-attacker.Joined:
	case <-time.After(10 * time.Second):
		t.Fatal("attacker PIA session did not come up")
	}
	attacker.SendGame([]byte{0x00, 0x01, 0xFF, 0, 0, 0, 1})

	// Wait for attacker to be dropped from l.peers.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		stillThere := false
		for _, l := range r.legs {
			if l.peers[aSelf] != nil {
				stillThere = true
			}
		}
		r.mu.Unlock()
		if !stillThere {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.mu.Lock()
	var attackerPresent, victimPresent bool
	for _, l := range r.legs {
		attackerPresent = l.peers[aSelf] != nil
		victimPresent = l.peers[vSelf] != nil && l.peers[vSelf].attached
	}
	r.mu.Unlock()
	if attackerPresent {
		t.Fatal("spoofed attacker peer was not dropped")
	}
	if !victimPresent {
		t.Fatal("victim peer was disrupted by attacker hijack attempt")
	}

	// Verify the attacker's 0xFF disconnect never reached the PS3 host.
	mu.Lock()
	for _, m := range hostGot {
		if len(m) > 0 && m[0] == 0xFF {
			mu.Unlock()
			t.Fatalf("attacker disconnect reached PS3 host: %x", m)
		}
	}
	mu.Unlock()

	// 3. Unregistered PID is also rejected and dropped.
	uc, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	defer uc.Close()
	uSelf := netip.MustParseAddrPort(uc.LocalAddr().String())
	unreg := &pia5.Joiner{Conn: uc, Host: srv, Cipher: cipher, PID: otherPID, HostPID: hostPID, Self: uSelf, Joined: make(chan struct{})}
	go unreg.Run(ctx)
	select {
	case <-unreg.Joined:
	case <-time.After(10 * time.Second):
		t.Fatal("unregistered PIA session did not come up")
	}
	unreg.SendGame([]byte{0x00, 0x03})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		stillThere := false
		for _, l := range r.legs {
			if l.peers[uSelf] != nil {
				stillThere = true
			}
		}
		r.mu.Unlock()
		if !stillThere {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.mu.Lock()
	for _, l := range r.legs {
		if l.peers[uSelf] != nil {
			r.mu.Unlock()
			t.Fatal("unregistered PID peer was not dropped")
		}
	}
	r.mu.Unlock()
}

// TestPendingBridgePeerCleanupAndLegExpiry verifies that a NAT-blocked bridged joiner probed via ProbeJoiner does not
// leak a nil/pending peer entry or permanently pin the leg alive.
func TestPendingBridgePeerCleanupAndLegExpiry(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	srv := netip.MustParseAddrPort(conn.LocalAddr().String())
	r := &Relay{
		Conn:           conn,
		Public:         srv,
		Bridge:         noopBridge{},
		LegTTL:         80 * time.Millisecond,
		PendingPeerTTL: 50 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.housekeeping(ctx)

	key := bytes.Repeat([]byte{0x33}, 32)
	if _, err := r.Register(ctx, LegSpec{Gathering: 77, HostPID: 2001, JoinerPID: 3001, SessionKey: hex.EncodeToString(key), Game: "ps3:natfail"}); err != nil {
		t.Fatal(err)
	}

	// Simulate NAT traversal probe to an unreachable address: creates a pending bridgePeer entry.
	deadAddr := netip.MustParseAddrPort("127.0.0.1:1")
	if err := r.ProbeJoiner(77, deadAddr); err != nil {
		t.Fatal(err)
	}

	// Confirm the pending entry was added initially.
	legs := r.Legs()
	if len(legs) != 1 || legs[0]["peers"].(int) != 1 {
		t.Fatalf("expected 1 leg with 1 pending peer, got %+v", legs)
	}

	// Wait for housekeeping to evict the stale pending peer and expire the leg.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.Legs()) == 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("pending bridged peer leaked leg: %+v", r.Legs())
}

func TestRelayUpdateWindow(t *testing.T) {
	r := new(Relay)
	spec := LegSpec{Gathering: 42, HostPID: 13, SessionKey: strings.Repeat("12", 32)}
	id, err := r.Register(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if !r.BeginUpdate() || r.BeginUpdate() {
		t.Fatal("idle registration should allow one updater")
	}
	if _, err = r.Register(t.Context(), spec); err == nil {
		t.Fatal("registration during update")
	}
	addr := netip.MustParseAddrPort("127.0.0.1:31001")
	if err = r.ProbeJoiner(42, addr); err == nil {
		t.Fatal("probe during update")
	}
	r.peers[addr] = r.legs[id]
	if r.legFor(nil, addr) != nil {
		t.Fatal("packet during update")
	}
	r.drainingUntil = time.Now().Add(-time.Second)
	if r.legFor(nil, addr) == nil {
		t.Fatal("admission did not resume")
	}
	spec.JoinerPID = 92
	if _, err = r.Register(t.Context(), spec); err != nil || r.BeginUpdate() {
		t.Fatal("recent join must prevent restart", err)
	}
	r.lastJoin = time.Now().Add(-2 * time.Minute)
	peer := &legPeer{}
	r.legs[id].peers[addr] = peer
	if r.BeginUpdate() {
		t.Fatal("pending player dropped")
	}
	peer.attached = true
	if r.BeginUpdate() {
		t.Fatal("connected player dropped")
	}
	delete(r.legs[id].peers, addr)
	if !r.BeginUpdate() {
		t.Fatal("idle relay refused restart")
	}
}

func TestRelayConcurrentUpdate(t *testing.T) {
	for range 100 {
		r := new(Relay)
		ch := make(chan bool, 1)
		go func() { ch <- r.BeginUpdate() }()
		_, err := r.Register(t.Context(), LegSpec{Gathering: 42, HostPID: 13, JoinerPID: 92, SessionKey: strings.Repeat("12", 32)})
		if (<-ch) != (err != nil) {
			t.Fatal("update and join should be mutually exclusive")
		}
	}
}
