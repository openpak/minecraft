package relay

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/pia5"
)

func TestSwitchGuestPassiveJoin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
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
	guest := gc.LocalAddr().(*net.UDPAddr).AddrPort()
	a := switchAdmission{Host: 33, Guest: 44, Key: make([]byte, 32)}
	c, _ := pia5.NewCipher(a.Key, 77)
	h := pia5.NewHost(c, hc.LocalAddr().(*net.UDPAddr).AddrPort(), 33, func(to netip.AddrPort, hd pia5.Header, n [8]byte, m []pia5.Message) {
		hc.WriteToUDPAddrPort(c.Seal(hd, n, m), to)
	})
	go func() {
		buf := make([]byte, 2048)
		for {
			n, ap, err := hc.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			h.Handle(ap, buf[:n])
		}
	}()
	var released atomic.Bool
	var lease string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Lease     string
			Port      uint16
			Gathering uint32
		}
		if r.Header.Get("Authorization") != "Bearer test" || r.URL.Path != "/internal/minecraft/peer" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Port != guest.Port() || q.Gathering != 77 || len(q.Lease) != 32 {
			t.Error("bad request")
			w.WriteHeader(400)
			return
		}
		if r.Method == "DELETE" {
			released.Store(q.Lease == lease)
			w.WriteHeader(204)
			return
		}
		lease = q.Lease
		h.ProbeTo(guest)
		json.NewEncoder(w).Encode(a)
	}))
	defer srv.Close()
	joined := false
	s := SwitchGuest{URL: srv.URL, Key: "test", Public: guest.Addr(), Gathering: 77, OnJoined: func(*pia5.Joiner) { joined = true; cancel() }}
	err := s.run(ctx, gc, guest.Port())
	if !errors.Is(err, context.Canceled) || !joined || !released.Load() {
		t.Fatalf("joined=%t released=%t error=%v", joined, released.Load(), err)
	}
}

func TestSwitchGuestRejectsRedirect(t *testing.T) {
	var followed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	s := SwitchGuest{URL: srv.URL, Key: "test"}
	if _, err := s.request(context.Background(), http.MethodPut, nil); err == nil || followed.Load() {
		t.Fatal("reservation followed a redirect")
	}
}
