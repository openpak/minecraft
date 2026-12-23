package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/openpak/minecraft/internal/pia5"
)

// SwitchListing contains only the data the friend service needs. Never
// forward the matchmaking session key or the guest endpoint.
type SwitchListing struct {
	Host      string `json:"host"`
	Guest     string `json:"guest"`
	Gathering uint32 `json:"gathering"`
	Field     string `json:"app_field,omitempty"`
}

// SwitchHostTrial is a single disposable superflat world and two previously
// verified linked accounts. The caller owns paired presence and removal.
type SwitchHostTrial struct {
	// In automatic mode stop offering the seat if the guest starts hosting.
	GuestAvailable                      func(context.Context) bool
	Console                             ConsoleJoin
	WiiUHost                            uint32
	URL, Key, HostAccount, GuestAccount string
	Bind                                netip.Addr
	Publish                             func(context.Context, SwitchListing) error
	Withdraw                            func(context.Context, SwitchListing) error
}

// PairedWiiUWorld requires one unambiguous host and the saved Peaceful
// superflat settings. Do not select the first room from a stale roster.
func PairedWiiUWorld(worlds []Gathering, host uint32) uint32 {
	var id uint32
	for _, g := range worlds {
		if g.HostPID != uint64(host) {
			continue
		}
		if id != 0 || host == 0 || g.Gathering == 0 || !g.acceptsSeat(host, true) {
			return 0
		}
		data, err := hex.DecodeString(g.Buffer)
		if err != nil || len(data) != 212 || data[194] != 0x3e || data[195] != 0x88 {
			return 0
		}
		id = g.Gathering
	}
	return id
}

func (s SwitchHostTrial) Run(ctx context.Context) (result ConsoleResult, err error) {
	cj := s.Console
	if cj.Gathering == 0 || cj.PID == 0 || s.WiiUHost == 0 || cj.PID == s.WiiUHost || !cj.Public.Is4() || cj.Public.IsUnspecified() || s.URL == "" || s.Key == "" || s.HostAccount == "" || s.GuestAccount == "" || s.HostAccount == s.GuestAccount || s.Publish == nil || s.Withdraw == nil || (s.Bind.IsValid() && !s.Bind.Is4()) {
		return result, errors.New("invalid Switch host trial")
	}
	worlds, err := cj.Nex.Gatherings(ctx)
	if err != nil {
		return result, err
	}
	if PairedWiiUWorld(worlds, s.WiiUHost) != cj.Gathering {
		return result, errors.New("Wii U trial world unavailable")
	}
	for port := 22970; port <= 22979; port++ {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: s.Bind.AsSlice(), Port: port})
		if err != nil {
			continue
		}
		defer conn.Close()
		return s.serve(ctx, conn, cj.RunSwitch, 10*time.Second)
	}
	return result, errors.New("no available Switch bridge port")
}

func (s SwitchHostTrial) serve(ctx context.Context, conn *net.UDPConn, join func(context.Context, SwitchSeat) (ConsoleResult, error), interval time.Duration) (result ConsoleResult, err error) {
	var id [20]byte
	rand.Read(id[:])
	cid := binary.BigEndian.Uint32(id[16:]) | 1
	port := conn.LocalAddr().(*net.UDPAddr).AddrPort().Port()
	body, _ := json.Marshal(map[string]any{"gathering": s.Console.Gathering, "host_account": s.HostAccount, "guest_account": s.GuestAccount, "cid": cid, "port": port, "lease": hex.EncodeToString(id[:16])})
	api := SwitchGuest{URL: s.URL, Key: s.Key}
	defer func() {
		_, releaseErr := api.reservation(context.WithoutCancel(ctx), http.MethodDelete, "host", body)
		err = errors.Join(err, releaseErr)
	}()
	a, err := api.reservation(ctx, http.MethodPut, "host", body)
	if err != nil {
		return result, err
	}
	if a.Gathering == 0 || a.AppField == "" || a.Joined {
		return result, errors.New("invalid Switch listing")
	}
	cipher, err := pia5.NewCipher(a.Key, a.Gathering)
	if err != nil {
		return result, err
	}
	host := pia5.NewSwitchHost(cipher, netip.AddrPortFrom(s.Console.Public, port), a.Host, a.Guest, func(to netip.AddrPort, hd pia5.Header, n [8]byte, m []pia5.Message) {
		conn.WriteToUDPAddrPort(cipher.Seal(hd, n, m), to)
	})
	host.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	host.CID = cid
	ctx, cancel := context.WithCancel(ctx)
	incoming := make(chan []byte, 128)
	ready := make(chan *pia5.Peer, 1)
	var chosen *pia5.Peer // callbacks run on the sole UDP reader
	host.NewPeer = func(p *pia5.Peer) {
		p.OnGame = func(b []byte) {
			if chosen == nil {
				chosen = p
				ready <- p
			}
			if chosen != p {
				return
			}
			select {
			case incoming <- b:
			default:
				cancel()
			}
		}
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		buf := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				cancel()
				return
			}
			host.Handle(from, append([]byte(nil), buf[:n]...))
		}
	}()
	defer func() { cancel(); conn.Close(); <-stopped }()
	go func() {
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				host.Tick()
			}
		}
	}()
	listing := SwitchListing{Host: fmt.Sprintf("%016x", a.Host), Guest: fmt.Sprintf("%016x", a.Guest), Gathering: a.Gathering, Field: a.AppField}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		listing.Field = ""
		err = errors.Join(err, s.Withdraw(cleanup, listing))
	}()
	if err = s.Publish(ctx, listing); err != nil {
		return result, err
	}
	var probed netip.AddrPort
	var done chan struct{}
	renew := func() (bool, error) {
		// Before the game connection starts, no station is monitoring
		// the source world. Withdraw promptly when it closes or fills.
		if done == nil && s.GuestAvailable != nil && !s.GuestAvailable(ctx) {
			return false, errors.New("Switch guest unavailable")
		}
		if done == nil && s.Console.Nex.URL != "" {
			worlds, e := s.Console.Nex.Gatherings(ctx)
			if e != nil || PairedWiiUWorld(worlds, s.WiiUHost) != s.Console.Gathering {
				return false, errors.New("Wii U listing expired")
			}
		}

		b, err := api.reservation(ctx, http.MethodPut, "host", body)
		if err != nil {
			return false, err
		}
		if a.Host != b.Host || a.Guest != b.Guest || a.Gathering != b.Gathering || !bytes.Equal(a.Key, b.Key) {
			return false, errors.New("Switch listing changed")
		}
		if b.Joined && b.Probe != "" {
			target, err := netip.ParseAddrPort(b.Probe)
			localTest := target.Addr().IsLoopback() && s.Console.Public.IsLoopback()
			if err != nil || !target.Addr().Is4() || target.Port() < 1024 || (!localTest && (!target.Addr().IsGlobalUnicast() || target.Addr().IsPrivate())) {
				return false, errors.New("invalid Switch probe endpoint")
			}
			if target != probed {
				host.ProbeTo(target)
				probed = target
			}
		}
		return b.Joined, nil
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	var joinedResult ConsoleResult
	defer func() {
		cancel()
		if done != nil {
			<-done
			result = joinedResult
		}
	}()
	var joinErr error
	admitted := false
	for {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-done:
			return joinedResult, joinErr
		case peer := <-ready:
			joined, err := renew()
			if err != nil {
				return result, err
			}
			if !joined {
				return result, errors.New("Switch seat not admitted")
			}
			seat := SwitchSeat{Superflat: true, WiiUHost: s.WiiUHost, Host: a.Host, Guest: a.Guest, Settings: [6]byte{0, 192, 0, 0, 0, 6}, Incoming: incoming, Send: peer.Send}
			done = make(chan struct{})
			go func() { defer close(done); joinedResult, joinErr = join(ctx, seat) }()
		case <-tick.C:
			joined, err := renew()
			if err != nil {
				return result, err
			}
			if (admitted || done != nil) && !joined {
				return result, errors.New("Switch guest left")
			}
			if err := s.Publish(ctx, listing); err != nil {
				return result, err
			}
			admitted = joined
		}
	}
}
