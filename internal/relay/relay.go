// Package relay owns the Wii U leg's UDP socket: nex registers a leg (gathering, host PID, session key) when a console joins the
// service's world; the first packet from a new address is matched to its leg by whether the leg's key opens it.
package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/pia5"
	"github.com/openpak/minecraft/internal/presence"
	"github.com/openpak/minecraft/internal/store"
)

// LegSpec registers a leg.
type LegSpec struct {
	Gathering  int64  `json:"gathering"`
	HostPID    uint32 `json:"host_pid"`
	JoinerPID  uint32 `json:"joiner_pid"`
	SessionKey string `json:"session_key"` // hex, never logged or stored
	// Game is the directory id of a game a player hosts on another console ("ps3:<room>"): the leg is a bridged one, the joiner's PIA
	// session is relayed to that game's host instead of the Java world (prds#177). JoinerPID is the Wii U joining it.
	Game string `json:"game,omitempty"`
}

// BridgedRVCID is the connection id of a bridged host's station URL (nex bridged.go bridgedRVCID): not the world's, so a probe request for
// it is told apart, and no live NEX connection has it.
const BridgedRVCID = 0xFFF2

// Bridge is the bridge to a game hosted on another console (internal/bridge). Prepare is nex's push at JoinMatchmakeSession: start the far
// leg now, the console's PIA session follows seconds later. Attach hands over the console's PIA peer once its first game message arrives
// (its PID is known by then): send puts one reliable message to the console, drop closes the peer. It returns the handler of the console's
// messages.
type Bridge interface {
	Prepare(game string, hostPID, joinerPID uint32) error
	Attach(game string, hostPID, joinerPID uint32, send func([]byte), drop func()) (func([]byte), error)
}

type legPeer struct {
	sess     *lce.Session // nil for bridged peers
	peer     *pia5.Peer
	added    time.Time
	attached bool // true for LCE peers, and for bridged peers once Bridge.Attach succeeds
}

type leg struct {
	id      int64
	spec    LegSpec
	key     []byte
	cipher  *pia5.Cipher
	host    *pia5.Host
	added   time.Time
	hostID  [20]byte
	peers   map[netip.AddrPort]*legPeer
	joiners map[uint32]bool // bridged JoinerPIDs registered for this leg
}

// Relay is the socket and its legs.
type Relay struct {
	Conn           net.PacketConn
	Public         netip.AddrPort
	Store          *store.Store
	Bridge         Bridge // nil: no bridged legs
	JavaAddr       string
	HostName       string
	ViewDistance   int
	LegTTL         time.Duration
	PendingPeerTTL time.Duration      // how long an unattached bridged peer may linger before eviction (default min(60s, LegTTL))
	Presence       *presence.Reporter // nil: players are not published to the account core

	mu                      sync.Mutex
	lastJoin, drainingUntil time.Time
	unmatched               map[netip.AddrPort]time.Time
	legs                    map[int64]*leg
	peers                   map[netip.AddrPort]*leg
	next                    int64
}

// BeginUpdate reserves a short restart window only on an idle relay.
// Keep the decision under the same lock as admission. The lease lapses
// automatically if the updater exits before systemd restarts the service.
func (r *Relay) BeginUpdate() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if now.Before(r.drainingUntil) || now.Sub(r.lastJoin) < time.Minute {
		return false
	}
	for _, l := range r.legs {
		if len(l.peers) > 0 {
			return false
		}
	}
	r.drainingUntil = now.Add(45 * time.Second)
	return true
}

// Register adds a leg and returns its id.
func (r *Relay) Register(ctx context.Context, s LegSpec) (int64, error) {
	key, err := hex.DecodeString(s.SessionKey)
	if err != nil || len(key) < 16 {
		return 0, fmt.Errorf("session_key: want hex of at least 16 bytes")
	}
	c, err := pia5.NewCipher(key, uint32(s.Gathering))
	if err != nil {
		return 0, err
	}
	// nex re-registers the world's leg every minute: the same gathering and key keeps the live leg (and its players)
	if s.Game != "" && (r.Bridge == nil || s.JoinerPID == 0) {
		return 0, fmt.Errorf("bridged leg %s: no bridge configured or no joiner_pid", s.Game)
	}
	if directory.FriendWorld(s.Game) != 0 {
		// Only the authenticated Wii U listener supplies this gathering. Do
		// not accept a pre-qualified route from the request body.
		router, ok := r.Bridge.(*SwitchRouter)
		if !ok || router == nil || router.AllowFriend == nil || s.Gathering <= 0 || s.Gathering > 1<<32-1 || s.HostPID == 0 || s.HostPID == s.JoinerPID {
			return 0, fmt.Errorf("invalid friend gathering")
		}
		s.Game = fmt.Sprintf("%s:%d", s.Game, s.Gathering)
	} else if strings.HasPrefix(s.Game, "switch:") {
		if _, err := trialID(s.Game, s.JoinerPID); err != nil {
			return 0, err
		}
	}
	r.mu.Lock()
	if time.Now().Before(r.drainingUntil) {
		r.mu.Unlock()
		return 0, fmt.Errorf("relay updating")
	}
	// Routine world registration happens each minute even on idle servers.
	if s.JoinerPID != 0 {
		r.lastJoin = time.Now()
	}
	for _, l := range r.legs {
		if l.spec.Gathering == s.Gathering && l.spec.HostPID == s.HostPID && string(l.key) == string(key) {
			if s.Game != l.spec.Game {
				r.mu.Unlock()
				return 0, fmt.Errorf("relay game changed")
			}
			if s.Game != "" && s.JoinerPID != 0 {
				if l.joiners == nil {
					l.joiners = map[uint32]bool{}
				}
				l.joiners[s.JoinerPID] = true
			}
			r.mu.Unlock()
			return l.id, r.prepare(s)
		}
	}
	r.mu.Unlock()
	var id int64
	if r.Store != nil {
		if id, err = r.Store.CreateLeg(ctx, s.Gathering, int64(s.HostPID), int64(s.JoinerPID)); err != nil {
			return 0, err
		}
	}
	r.mu.Lock()
	if r.legs == nil {
		r.legs, r.peers = map[int64]*leg{}, map[netip.AddrPort]*leg{}
	}
	if id == 0 {
		r.next++
		id = r.next
	}
	l := &leg{id: id, spec: s, key: key, cipher: c, added: time.Now(), peers: map[netip.AddrPort]*legPeer{}}
	if s.Game != "" && s.JoinerPID != 0 {
		l.joiners = map[uint32]bool{s.JoinerPID: true}
	}
	rand.Read(l.hostID[:])
	l.host = pia5.NewHost(c, r.Public, s.HostPID, func(to netip.AddrPort, h pia5.Header, n [8]byte, msgs []pia5.Message) {
		r.Conn.WriteTo(c.Seal(h, n, msgs), net.UDPAddrFromAddrPort(to))
	})
	l.host.NewPeer = func(p *pia5.Peer) { r.newPeer(l, p) }
	if s.Game != "" {
		l.host.SetRVCID(BridgedRVCID)
	}
	r.legs[id] = l
	r.mu.Unlock()
	slog.Info("leg registered", "leg", id, "gathering", s.Gathering, "host_pid", s.HostPID, "game", s.Game)
	return id, r.prepare(s)
}

// prepare starts the far leg of a bridged join (a no-op for the world's leg). It runs outside r.mu.
func (r *Relay) prepare(s LegSpec) error {
	if s.Game == "" {
		return nil
	}
	return r.Bridge.Prepare(s.Game, s.HostPID, s.JoinerPID)
}

func (r *Relay) newPeer(l *leg, p *pia5.Peer) {
	if l.spec.Game != "" {
		r.bridgePeer(l, p)
		return
	}
	var sid int64
	cfg := lce.Config{JavaAddr: r.JavaAddr, HostName: r.HostName, HostID: l.hostID, ViewDistance: r.ViewDistance, Log: slog.Default().With("leg", l.id)}
	var leave func()
	cfg.Joined = func(string) {
		leave = r.Presence.Join(p.PID())
		if r.Store != nil {
			sid, _ = r.Store.StartSession(context.Background(), l.id, int64(p.PID()))
		}
	}
	cfg.Left = func(reason string, chunks int64) {
		if leave != nil {
			go leave()
		}
		if r.Store != nil && sid != 0 {
			r.Store.EndSession(context.Background(), sid, reason, chunks)
		}
		l.host.Close(p.Addr)
		r.mu.Lock()
		if cur, ok := l.peers[p.Addr]; ok && cur.peer == p {
			delete(l.peers, p.Addr)
		}
		if r.peers[p.Addr] == l {
			delete(r.peers, p.Addr)
		}
		r.mu.Unlock()
	}
	sess := lce.NewSession(cfg, p, l.spec.HostPID)
	r.mu.Lock()
	l.peers[p.Addr] = &legPeer{sess: sess, peer: p, added: time.Now(), attached: true}
	r.mu.Unlock()
}

// ProbeJoiner has the leg of a gathering probe a joiner's public address (the joiner asked the NEX server to make the host do so).
func (r *Relay) ProbeJoiner(gathering int64, a netip.AddrPort) error {
	r.mu.Lock()
	var host *pia5.Host
	for _, l := range r.legs {
		if l.spec.Gathering == gathering {
			if time.Now().Before(r.drainingUntil) {
				r.mu.Unlock()
				return fmt.Errorf("relay updating")
			}
			r.lastJoin = time.Now()
			host = l.host
		}
	}
	r.mu.Unlock()
	if host == nil {
		return fmt.Errorf("no leg for gathering %d", gathering)
	}
	slog.Info("probing joiner", "gathering", gathering, "to", a.String())
	host.ProbeTo(a)
	return nil
}

// Legs lists the registered legs (no keys).
func (r *Relay) Legs() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, l := range r.legs {
		out = append(out, map[string]any{"id": l.id, "gathering": l.spec.Gathering, "host_pid": l.spec.HostPID, "peers": len(l.peers)})
	}
	return out
}

// Serve reads the socket until it closes.
func (r *Relay) Serve(ctx context.Context) error {
	go r.housekeeping(ctx)
	buf := make([]byte, 2048)
	for {
		n, from, err := r.Conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		b := append([]byte(nil), buf[:n]...)
		ap := from.(*net.UDPAddr).AddrPort()
		if l := r.legFor(b, ap); l != nil {
			l.host.Handle(ap, b)
		}
	}
}

func (r *Relay) legFor(b []byte, from netip.AddrPort) *leg {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Now().Before(r.drainingUntil) {
		return nil
	}
	if l := r.peers[from]; l != nil {
		return l
	}
	if r.unmatched == nil {
		r.unmatched = map[netip.AddrPort]time.Time{}
	}
	for _, l := range r.legs {
		if _, _, msgs, err := l.cipher.Open(b); err == nil {
			// Late game and keepalive traffic must not recreate a dropped
			// bridge peer. A new endpoint starts with traversal or station setup.
			if l.spec.Game != "" {
				setup := false
				for _, m := range msgs {
					if m.Proto == pia5.ProtoProbe || (m.Proto == pia5.ProtoStation && len(m.Payload) >= 91 && m.Payload[0] == 1) {
						setup = true
						break
					}
				}
				if !setup {
					return nil
				}
			}
			r.lastJoin = time.Now()
			r.peers[from] = l
			slog.Info("console connected", "leg", l.id, "peer", from.String())
			if r.Store != nil {
				go r.Store.Connected(context.Background(), l.id, from.String())
			}
			return l
		}
	}
	// a packet no leg's key opens: logged once a minute per address (a joiner with another session key, or a stray datagram)
	if len(r.unmatched) > 1000 { // ponytail: strays are rare; start over rather than keep a clock
		r.unmatched = map[netip.AddrPort]time.Time{}
	}
	if t, ok := r.unmatched[from]; !ok || time.Since(t) > time.Minute {
		r.unmatched[from] = time.Now()
		slog.Info("packet no leg opens", "peer", from.String(), "len", len(b), "legs", len(r.legs))
	}
	return nil
}

func (r *Relay) housekeeping(ctx context.Context) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	sweepEvery := 30 * time.Second
	if r.LegTTL > 0 && r.LegTTL < sweepEvery {
		sweepEvery = r.LegTTL
	}
	if r.PendingPeerTTL > 0 && r.PendingPeerTTL < sweepEvery {
		sweepEvery = r.PendingPeerTTL
	}
	lastSweep := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(lastSweep) >= sweepEvery {
			r.sweep()
			lastSweep = time.Now()
		}
		r.mu.Lock()
		legs := make([]*leg, 0, len(r.legs))
		for _, l := range r.legs {
			legs = append(legs, l)
		}
		r.mu.Unlock()
		for _, l := range legs {
			l.host.Tick()
		}
	}
}

// sweep evicts stale unattached bridged peers (e.g. failed NAT traversal) and drops idle legs whose TTL has elapsed.
func (r *Relay) sweep() {
	ttl := r.LegTTL
	if ttl == 0 {
		ttl = 5 * time.Minute
	}
	pendingTTL := r.PendingPeerTTL
	if pendingTTL == 0 {
		pendingTTL = 60 * time.Second
		if ttl < pendingTTL {
			pendingTTL = ttl
		}
	}
	type stalePeer struct {
		host *pia5.Host
		addr netip.AddrPort
	}
	var closePeers []stalePeer
	r.mu.Lock()
	now := time.Now()
	for id, l := range r.legs {
		for addr, pe := range l.peers {
			if !pe.attached && now.Sub(pe.added) > pendingTTL {
				delete(l.peers, addr)
				if r.peers[addr] == l {
					delete(r.peers, addr)
				}
				closePeers = append(closePeers, stalePeer{host: l.host, addr: addr})
				slog.Info("pending bridged peer dropped", "leg", id, "peer", addr.String())
			}
		}
		if len(l.peers) == 0 && now.Sub(l.added) > ttl {
			delete(r.legs, id)
			slog.Info("leg dropped, never connected", "leg", id)
		}
	}
	r.mu.Unlock()
	for _, sp := range closePeers {
		sp.host.Close(sp.addr)
	}
}
