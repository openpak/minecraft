package relay

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/pia5"
)

func TestSwitchHostTrialUDP(t *testing.T) {
	t.Run("guest initiates", func(t *testing.T) { checkSwitchHostUDP(t, false) })
	t.Run("host initiates", func(t *testing.T) { checkSwitchHostUDP(t, true) })
}
func checkSwitchHostUDP(t *testing.T, passive bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	bind := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	hc, gc := bind(), bind()
	host, guest := hc.LocalAddr().(*net.UDPAddr).AddrPort(), gc.LocalAddr().(*net.UDPAddr).AddrPort()
	a := switchAdmission{Host: 1<<45 | 33, Guest: 1<<46 | 44, Gathering: 123, Key: make([]byte, 32), AppField: "field"}
	var released, admitted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Gathering uint32
			Port      uint16
			Lease     string
		}
		if r.URL.Path != "/internal/minecraft/host" || r.Header.Get("Authorization") != "Bearer test" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Gathering != 77 || q.Port != host.Port() || len(q.Lease) != 32 {
			t.Error("bad request")
			w.WriteHeader(400)
			return
		}
		if r.Method == "DELETE" {
			released.Store(true)
			w.WriteHeader(204)
			return
		}
		b := a
		b.Joined = admitted.Load()
		if b.Joined && passive {
			b.Probe = guest.String()
		}
		json.NewEncoder(w).Encode(b)
	}))
	defer srv.Close()
	received := make(chan string, 1)
	c, _ := pia5.NewCipher(a.Key, a.Gathering)
	joined := make(chan struct{})
	j := &pia5.Joiner{Conn: gc, Self: guest, Host: host, Passive: passive, HostPID: a.Host, PID: a.Guest, Cipher: c, Joined: joined, OnGame: func(msg []byte) { received <- string(msg) }}
	withdrawn := false
	trial := SwitchHostTrial{Console: ConsoleJoin{Gathering: 77, Public: host.Addr()}, WiiUHost: 9, URL: srv.URL, Key: "test",
		Publish: func(ctx context.Context, listing SwitchListing) error {
			if listing.Host != "0000200000000021" || listing.Guest != "000040000000002c" || listing.Gathering != 123 || listing.Field != a.AppField {
				t.Error("wrong presence")
			}
			if admitted.Swap(true) {
				return nil
			}
			go j.Run(ctx)
			go func() {
				select {
				case <-joined:
					j.SendGame([]byte("guest"))
				case <-ctx.Done():
				}
			}()
			return nil
		},
		Withdraw: func(_ context.Context, l SwitchListing) error {
			withdrawn = l.Gathering == 123 && l.Field == ""
			return nil
		}}
	res, err := trial.serve(ctx, hc, func(ctx context.Context, seat SwitchSeat) (ConsoleResult, error) {
		if seat.Host != a.Host || seat.Guest != a.Guest || seat.WiiUHost != 9 || !seat.Superflat {
			t.Error("incorrect seat")
		}
		select {
		case b := <-seat.Incoming:
			if string(b) != "guest" {
				t.Error("guest payload")
			}
		case <-ctx.Done():
			return ConsoleResult{}, ctx.Err()
		}
		seat.Send([]byte("host"))
		select {
		case b := <-received:
			if b != "host" {
				t.Error("host payload")
			}
		case <-ctx.Done():
			return ConsoleResult{}, ctx.Err()
		}
		return ConsoleResult{Gathering: 77}, nil
	}, 100*time.Millisecond)
	if err != nil || res.Gathering != 77 || !withdrawn || !released.Load() {
		t.Fatalf("withdrawn=%v released=%v err=%v", withdrawn, released.Load(), err)
	}
}

func TestPairedWiiUWorld(t *testing.T) {
	b := make([]byte, 212)
	b[0], b[1], b[194], b[195] = 8, 0x81, 0x3e, 0x88
	g := Gathering{Gathering: 12, OwnerPID: 7, HostPID: 7, Participants: []uint64{7}, Max: 8, Open: true, Buffer: hex.EncodeToString(b)}
	other := g
	other.HostPID = 8
	if PairedWiiUWorld([]Gathering{other, g}, 7) != 12 {
		t.Fatal("paired room missing")
	}
	old := g
	old.Gathering = 11
	for _, worlds := range [][]Gathering{nil, {other}, {old, g}, {g, old}, {g, g}} {
		if PairedWiiUWorld(worlds, 7) != 0 {
			t.Fatal("ambiguous or missing host")
		}
	}
	for _, change := range []func(*Gathering){
		func(x *Gathering) { x.Open = false },
		func(x *Gathering) { x.Participants = []uint64{7, 9} },
		func(x *Gathering) { x.OwnerPID = 9 },
		func(x *Gathering) { x.Gathering = 0 },
		func(x *Gathering) { b[195] = 0xc9; x.Buffer = hex.EncodeToString(b); b[195] = 0x88 },
		func(x *Gathering) { b[194] = 0x3f; x.Buffer = hex.EncodeToString(b) },
	} {
		x := g
		change(&x)
		if PairedWiiUWorld([]Gathering{x}, 7) != 0 {
			t.Fatal("ineligible world")
		}
	}
}

func TestWithdrawClosedWiiUWorld(t *testing.T) {
	t.Run("source closed", func(t *testing.T) { checkWithdrawal(t, nil, "Wii U listing expired") })
	t.Run("guest hosting", func(t *testing.T) {
		checkWithdrawal(t, func(context.Context) bool { return false }, "Switch guest unavailable")
	})
}

func checkWithdrawal(t *testing.T, available func(context.Context) bool, want string) {
	var released, withdrawn atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode([]Gathering{})
		case http.MethodPut:
			json.NewEncoder(w).Encode(switchAdmission{Host: 1<<45 | 33, Guest: 1<<46 | 44, Gathering: 123, Key: make([]byte, 32), AppField: "field"})
		case http.MethodDelete:
			released.Store(true)
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	hc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer hc.Close()
	trial := SwitchHostTrial{Console: ConsoleJoin{Gathering: 77, Public: hc.LocalAddr().(*net.UDPAddr).AddrPort().Addr(), Nex: Nex{URL: srv.URL, Key: "test"}}, WiiUHost: 9, URL: srv.URL, Key: "test",
		Publish:  func(context.Context, SwitchListing) error { return nil },
		Withdraw: func(context.Context, SwitchListing) error { withdrawn.Store(true); return nil }}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	trial.GuestAvailable = available
	_, err = trial.serve(ctx, hc, nil, 10*time.Millisecond)
	if err == nil || err.Error() != want || !released.Load() || !withdrawn.Load() {
		t.Fatal("stale reservation", err)
	}
}
