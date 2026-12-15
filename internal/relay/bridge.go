package relay

import (
	"log/slog"
	"time"

	"github.com/openpak/minecraft/internal/pia5"
)

// bridgePeer wires a Wii U console that joined a bridged game (a game a player hosts on another console) to the bridge: its PID is known
// from its first game message, so the session is looked up then, not when the packet that created the peer arrives.
func (r *Relay) bridgePeer(l *leg, p *pia5.Peer) {
	r.mu.Lock()
	l.peers[p.Addr] = &legPeer{peer: p, added: time.Now()} // pending until Attach succeeds; evicted after PendingPeerTTL if NAT fails
	r.mu.Unlock()
	var handle func([]byte)
	var failed bool
	p.OnGame = func(msg []byte) {
		if failed {
			return
		}
		if handle == nil {
			pid := p.PID()
			r.mu.Lock()
			allowed := len(l.joiners) == 0 || l.joiners[pid]
			r.mu.Unlock()
			if !allowed {
				failed = true
				slog.Warn("bridged console refused: unexpected pid", "leg", l.id, "game", l.spec.Game, "pid", pid)
				r.dropPeer(l, p)
				return
			}
			h, err := r.Bridge.Attach(l.spec.Game, l.spec.HostPID, pid, p.Send, func() { r.dropPeer(l, p) })
			if err != nil {
				failed = true
				slog.Warn("bridged console refused", "leg", l.id, "game", l.spec.Game, "pid", pid, "err", err)
				r.dropPeer(l, p)
				return
			}
			r.mu.Lock()
			if cur, ok := l.peers[p.Addr]; ok && cur.peer == p {
				cur.attached = true
			} else {
				l.peers[p.Addr] = &legPeer{peer: p, added: time.Now(), attached: true}
			}
			r.mu.Unlock()
			handle = h
		}
		handle(msg)
	}
}

// dropPeer forgets a console's PIA peer: its address may join again.
func (r *Relay) dropPeer(l *leg, p *pia5.Peer) {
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
