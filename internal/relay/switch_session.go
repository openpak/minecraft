package relay

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/pia5"
)

// SwitchRouter handles paired and explicitly friend-visible worlds. The normal
// directory and its PS3 routes are independent of these temporary listings.
type SwitchRouter struct {
	Other       Bridge
	AllowFriend func(context.Context, string, uint32, string, string) bool
	Guest       SwitchGuest
	Resolve     func(context.Context, uint32) (string, error)
	HostName    func(context.Context, string, uint32) (string, error)
	Hello       []byte
	Context     context.Context
	active      sync.Map
}

func trialID(game string, pid uint32) (uint32, error) {
	fields := strings.Split(game, ":")
	if len(fields) == 4 && len(fields[3]) == 16 {
		if _, err := hex.DecodeString(fields[3]); err == nil {
			fields = fields[:3]
		}
	}
	if len(fields) == 3 && fields[0] == "switch" && pid != 0 && fields[2] == strconv.FormatUint(uint64(pid), 10) {
		if id, err := strconv.ParseUint(fields[1], 10, 32); err == nil && id != 0 {
			return uint32(id), nil
		}
	}
	return 0, errors.New("no Switch pairing for this player")
}

type switchRoute struct {
	gid       uint32
	listing   string
	gathering uint32
}

func (r *SwitchRouter) route(game string, host, pid uint32) (switchRoute, error) {
	if pos := strings.LastIndexByte(game, ':'); pos > 0 {
		if id := directory.FriendWorld(game[:pos]); id != 0 {
			wu, err := strconv.ParseUint(game[pos+1:], 10, 32)
			if err != nil || wu == 0 || host == 0 || pid == 0 || host == pid || r.AllowFriend == nil {
				return switchRoute{}, errors.New("invalid Switch friend route")
			}
			return switchRoute{gid: id, listing: game[:pos], gathering: uint32(wu)}, nil
		}
	}
	gid, err := trialID(game, pid)
	return switchRoute{gid: gid}, err
}

func (r *SwitchRouter) Prepare(game string, host, pid uint32) error {
	if !strings.HasPrefix(game, "switch:") && r.Other != nil {
		return r.Other.Prepare(game, host, pid)
	}
	_, err := r.route(game, host, pid)
	return err
}
func (r *SwitchRouter) Attach(game string, host, pid uint32, send func([]byte), drop func()) (func([]byte), error) {
	if !strings.HasPrefix(game, "switch:") && r.Other != nil {
		return r.Other.Attach(game, host, pid, send, drop)
	}
	route, err := r.route(game, host, pid)
	if err != nil {
		return nil, err
	}
	if host == pid || host == 0 || r.Resolve == nil || r.HostName == nil || len(r.Hello) != 641 {
		return nil, errors.New("invalid Switch pairing")
	}
	if _, loaded := r.active.LoadOrStore(pid, true); loaded {
		return nil, errors.New("Switch guest already attached")
	}
	ctx, cancel := context.WithCancel(r.Context)
	in := make(chan []byte, 128)
	go func() {
		defer r.active.Delete(pid)
		defer drop()
		defer cancel()
		g := r.Guest
		g.Gathering = route.gid
		lookup, stop := context.WithTimeout(ctx, 8*time.Second)
		defer stop()
		var err error
		if g.HostAccount, err = r.Resolve(lookup, host); err != nil {
			return
		}
		if g.GuestAccount, err = r.Resolve(lookup, pid); err != nil {
			return
		}
		if route.listing != "" {
			if guest, err := r.HostName(lookup, g.GuestAccount, pid); err != nil || guest == "" || !r.AllowFriend(lookup, route.listing, route.gathering, g.HostAccount, g.GuestAccount) {
				return
			}
		}
		name, err := r.HostName(lookup, g.HostAccount, host)
		if err != nil || name == "" {
			slog.Warn("Switch host has no matching Wii U account name")
			return
		}
		s := &switchSession{host: host, hostName: name, pid: pid, send: send, hello: r.Hello}
		err = s.run(ctx, g, in)
		slog.Info("Switch session ended", "gathering", route.gid,
			"hello", s.name != "", "roster", s.greeted, "prelogin", s.prelogin, "login", s.login,
			"spawn", s.spawn, "chunks", s.chunks, "positionAck", s.positionAck, "err", err)
	}()
	return func(b []byte) {
		// During account lookup and traversal the console is already ticking.
		// Coalesce ticks so they cannot displace the opening messages.
		if len(b) == 2 && b[0] == 0 && b[1] == 3 && len(in) > 0 {
			return
		}
		select {
		case in <- b:
		case <-ctx.Done():
		default:
			cancel()
		}
	}, nil
}

// Keep packet boundaries only. Never retain player data in diagnostics.
type packetHistory struct {
	entries [12]struct {
		id   byte
		size int
	}
	next int
}

func (h *packetHistory) record(p walk.Packet) {
	e := &h.entries[h.next]
	e.id, e.size = p.ID, len(p.Raw)
	h.next = (h.next + 1) % len(h.entries)
}

func (h *packetHistory) String() string {
	var parts []string
	for i := range h.entries {
		e := h.entries[(h.next+i)%len(h.entries)]
		if e.size != 0 {
			parts = append(parts, fmt.Sprintf("%02x/%d", e.id, e.size))
		}
	}
	return strings.Join(parts, ",")
}

type switchSession struct {
	host, pid                       uint32
	hello                           []byte
	send                            func([]byte)
	name, hostName                  string
	hostUID, guestUID               [20]byte
	world                           walk.SwitchHost
	buffers                         [3][]byte
	history                         [3]packetHistory
	station                         *pia5.Joiner
	greeted, prelogin, login, spawn bool
	positionAck                     bool
	chunks                          int
}

func (s *switchSession) run(ctx context.Context, g SwitchGuest, in <-chan []byte) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan *pia5.Joiner, 1)
	messages := make(chan []byte, 512)
	done := make(chan struct{})
	var runErr error
	g.OnJoined = func(j *pia5.Joiner) { ready <- j }
	g.OnGame = func(b []byte) {
		select {
		case messages <- b:
		case <-ctx.Done():
		default:
			cancel()
		}
	}
	go func() { defer close(done); runErr = g.Run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return runErr
	case <-deadline.C:
		return errors.New("Switch mesh timed out")
	case s.station = <-ready:
	}
	hostIdle := time.NewTimer(30 * time.Second)
	defer hostIdle.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return runErr
		case <-deadline.C:
			return errors.New("Wii U idle")
		case <-hostIdle.C:
			return errors.New("Switch host idle")
		case b := <-in:
			deadline.Reset(20 * time.Second)
			if err := s.fromConsole(b); err != nil {
				return err
			}
		case b := <-messages:
			hostIdle.Reset(30 * time.Second)
			if err := s.fromHost(b); err != nil {
				return err
			}
		}
	}
}

func (s *switchSession) fromConsole(b []byte) error {
	if len(b) >= 110 && b[0] == 0xfe && s.name == "" {
		s.name = switchName(b[85:101])
		if s.name == "" {
			return errors.New("missing guest name")
		}
		copy(s.guestUID[:], b[5:25])
		uid := lce.SwitchUID(s.station.PID)
		s.world.IDs.Pair(s.guestUID[:], uid[:])
		s.station.SendGame(lce.SwitchHello(s.station.PID, s.name))
		return nil
	}
	if len(b) < 2 || b[0] != 0 || s.name == "" {
		return nil
	}
	if b[1] == 3 {
		s.station.SendGame([]byte{0, 3})
		return nil
	}
	if b[1] != 1 || !s.greeted {
		return nil
	}
	packets, err := s.read(0, b[2:], walk.WiiU)
	if err != nil {
		return err
	}
	for _, p := range packets {
		var out []byte
		switch p.ID {
		case 0x87:
			s.positionAck = s.spawn
			out = p.Raw
		case 0xe8:
			out = lce.SwitchPreLogin(s.name)
		case 1:
			if !s.prelogin {
				return errors.New("early login")
			}
			out = lce.SwitchLogin(s.station.PID, s.name)
		default:
			out = walk.Translate(p, walk.WiiU, walk.Switch, &s.world.IDs)
		}
		s.station.SendGame(append([]byte{0, 1}, out...))
	}
	return nil
}

func (s *switchSession) read(ch int, b []byte, d walk.Dialect) ([]walk.Packet, error) {
	if len(s.buffers[ch])+len(b) > 1<<20 {
		return nil, errors.New("oversized game packet")
	}
	pk, rest, err := walk.Walk(append(s.buffers[ch], b...), d)
	s.buffers[ch] = rest
	for _, p := range pk {
		s.history[ch].record(p)
	}
	if err != nil {
		return nil, fmt.Errorf("channel %d: %w (previous=%s fragment=%d remaining=%d)", ch, err, &s.history[ch], len(b), len(rest))
	}
	return pk, nil
}

func (s *switchSession) fromHost(b []byte) error {
	if len(b) == 1793 && b[0] == 0xff && !s.greeted && s.name != "" {
		if binary.LittleEndian.Uint64(b[17:]) != s.station.HostPID || binary.LittleEndian.Uint64(b[241:]) != s.station.PID {
			return errors.New("unexpected Switch roster")
		}
		ff := append([]byte(nil), s.hello...)
		copy(s.hostUID[:], b[1:21])
		copy(ff[1:21], s.hostUID[:])
		binary.BigEndian.PutUint32(ff[29:], s.host)
		// Each Wii U row has separate account and Mii names. The Switch
		// nickname is display text only. Never use it as the account name.
		if s.hostName == "" {
			return errors.New("missing linked Wii U host name")
		}
		putSwitchName(ff[33:55], s.hostName)
		putRosterDisplay(ff[55:77], switchName(b[41:57]))
		copy(ff[81:101], s.guestUID[:])
		binary.BigEndian.PutUint32(ff[109:], s.pid)
		putSwitchName(ff[113:135], s.name)
		putRosterDisplay(ff[135:157], s.name)
		s.greeted = true
		s.send(ff)
		return nil
	}
	if !s.greeted || len(b) < 3 || b[0] != 0 || (b[1] != 1 && b[1] != 2) {
		return nil
	}
	ch := b[1]
	packets, err := s.read(int(ch), b[2:], walk.Switch)
	if err != nil {
		return err
	}
	var batch []byte
	for _, p := range packets {
		switch p.ID {
		case 0:
			if !s.login {
				token := binary.BigEndian.Uint32(p.Raw[1:])
				s.station.SendGame(binary.AppendUvarint([]byte{0, 1, 0xe2}, uint64(token)))
				continue
			}
		case 2:
			if binary.BigEndian.Uint16(p.Raw[1:]) != walk.Switch.NetVersion() || len(p.UIDs) != 1 {
				return errors.New("unsupported Switch prelogin")
			}
			i := p.UIDs[0]
			s.world.IDs.Pair(s.hostUID[:], p.Raw[i:i+32])
			s.prelogin = true
		case 1:
			s.login = true
		case 0xd6:
			s.spawn = true
		case 0x33:
			s.chunks++
		}
		out, err := s.world.Convert(p)
		if err != nil {
			return fmt.Errorf("Switch packet %02x: %w", p.ID, err)
		}
		if p.ID == 2 {
			// Native Wii U pre-login repeats the account name from the roster.
			// Switch sends an account string here. Keep the paired UID and flags.
			out, err = hostPreLogin(out, p.UIDs[0], s.hostName)
			if err != nil {
				return err
			}
		}
		batch = append(batch, out...)
	}
	for len(batch) > 0 {
		n := min(len(batch), 5120)
		s.send(append([]byte{0, ch}, batch[:n]...))
		batch = batch[n:]
	}
	return nil
}
func switchName(b []byte) string {
	name, _, _ := strings.Cut(string(b), "\x00")
	return name
}
func putSwitchName(b []byte, s string) { clear(b); copy(b, s) }

// Only replace the length-prefixed host string. The six bytes before the
// first UID include the count and must stay in the host's dialect layout.
func hostPreLogin(b []byte, uid int, name string) ([]byte, error) {
	if len(b) < 5 || name == "" {
		return nil, walk.ErrBad
	}
	off := 5 + 2*int(binary.BigEndian.Uint16(b[3:]))
	if off+6 != uid || uid > len(b) {
		return nil, walk.ErrBad
	}
	units := utf16.Encode([]rune(name))
	out := binary.BigEndian.AppendUint16(append([]byte(nil), b[:3]...), uint16(len(units)))
	for _, c := range units {
		out = binary.BigEndian.AppendUint16(out, c)
	}
	return append(out, b[off:]...), nil
}

// A Mii name occupies ten UTF-16BE units followed by a terminator.
func putRosterDisplay(dst []byte, name string) {
	clear(dst)
	for _, r := range name {
		n := utf16.RuneLen(r)
		if len(dst) < 2*(n+1) {
			break
		}
		if n == 2 {
			hi, lo := utf16.EncodeRune(r)
			binary.BigEndian.PutUint16(dst, uint16(hi))
			dst = dst[2:]
			r = lo
		}
		binary.BigEndian.PutUint16(dst, uint16(r))
		dst = dst[2:]
	}
}
