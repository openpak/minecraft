package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/pia5"
)

// Explicitly opt in only with a disposable world and two dedicated accounts.
// The Wii U side is a loopback simulation using the captured protocol.
func TestSwitchLiveRelay(t *testing.T) {
	gid := os.Getenv("MC_SWITCH_TRIAL")
	if gid == "" {
		t.Skip("live Switch Edition host required")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	if err := lce.WriteSyntheticTemplates(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINECRAFT_LCE_TMPL_DIR", dir)
	var hold time.Duration
	if v := os.Getenv("MC_SWITCH_HOLD"); v != "" {
		var err error
		hold, err = time.ParseDuration(v)
		if err != nil || hold < 0 || hold > 10*time.Minute {
			t.Fatal("MC_SWITCH_HOLD must be a duration between 0s and 10m")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second+hold)
	defer cancel()
	g := SwitchGuest{Public: netip.MustParseAddrPort(os.Getenv("MINECRAFT_SERVICE_STATION")).Addr(), Bind: netip.MustParseAddrPort(os.Getenv("MINECRAFT_RELAY_ADDR")).Addr(), URL: os.Getenv("MINECRAFT_SWITCH_NEX_URL"), Key: os.Getenv("MINECRAFT_INTERNAL_KEY")}
	w := &directory.WiiU{ResolveURL: os.Getenv("MINECRAFT_RESOLVE_URL"), ResolveKey: os.Getenv("MINECRAFT_RESOLVE_KEY")}
	if w.ResolveURL == "" || w.ResolveKey == "" {
		t.Fatal("missing Wii U resolver settings")
	}
	linked := func(key string) (uint32, string) {
		t.Helper()
		account := os.Getenv(key)
		if account == "" {
			t.Fatalf("missing %s", key)
		}
		pid, err := w.ResolveAccount(ctx, account)
		if err != nil {
			t.Fatalf("no Wii U link for %s", key)
		}
		resolved, err := w.ResolvePID(ctx, pid)
		if err != nil || resolved != account {
			t.Fatalf("inconsistent Wii U identity for %s", key)
		}
		name, err := w.LinkedWiiUName(ctx, account, pid)
		if err != nil {
			t.Fatalf("missing Wii U name for %s", key)
		}
		return pid, name
	}
	hp, _ := linked("MINECRAFT_TEST_HOST")
	gp, name := linked("MINECRAFT_TEST_GUEST")
	if hp == gp {
		t.Fatal("use two distinct linked accounts")
	}
	router := &SwitchRouter{Context: ctx, Guest: g, Hello: lce.Tmpl("hello_ff.bin"), Resolve: w.ResolvePID, HostName: w.LinkedWiiUName}
	listen := func() net.PacketConn {
		c, e := net.ListenPacket("udp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	srv, cli := listen(), listen()
	addr := netip.MustParseAddrPort(srv.LocalAddr().String())
	r := &Relay{Conn: srv, Public: addr, Bridge: router}
	key := make([]byte, 32)
	rand.Read(key)
	if _, err := r.Register(ctx, LegSpec{Gathering: 63, HostPID: hp, JoinerPID: gp, SessionKey: hex.EncodeToString(key), Game: "switch:" + gid + ":" + strconv.FormatUint(uint64(gp), 10)}); err != nil {
		t.Fatal(err)
	}
	go r.Serve(ctx)
	c, _ := pia5.NewCipher(key, 63)
	j := &pia5.Joiner{Conn: cli, Host: addr, Self: netip.MustParseAddrPort(cli.LocalAddr().String()), PID: uint64(gp), HostPID: uint64(hp), Cipher: c, Joined: make(chan struct{})}
	cl := &lce.Client{Name: name, PID: gp, HostPID: hp, Send: j.SendGame, Log: log}
	j.OnGame = cl.OnGame
	go j.Run(ctx)
	select {
	case <-j.Joined:
	case <-ctx.Done():
		t.Fatal("Wii U mesh timeout")
	}
	cl.Start()
	defer cl.Stop()
	var until time.Time
	var seen bool
	var lastPackets int
	for ctx.Err() == nil {
		time.Sleep(100 * time.Millisecond)
		st := cl.Stats()
		// Stats survive a disconnect. Never pass on a stale chunk count.
		_, active := router.active.Load(gp)
		seen = seen || active || st.HostHello
		if seen && !active {
			t.Fatalf("relay closed after %d chunks", st.Chunks)
		}
		if st.StreamError != nil || st.Disconnect != "" {
			t.Fatalf("stream error=%v disconnect=%q", st.StreamError, st.Disconnect)
		}
		if st.Login && st.InWorld && st.Chunks >= 100 {
			if hold > 0 {
				if until.IsZero() {
					until = time.Now().Add(hold)
				}
				if time.Now().Before(until) {
					lastPackets = st.Packets
					continue
				}
				if st.Packets == lastPackets {
					continue
				}
			}
			t.Logf("Wii U client accepted spawn and received %d chunk messages", st.Chunks)
			cancel()
			time.Sleep(time.Second)
			return
		}
	}
	st := cl.Stats()
	t.Fatalf("hello=%t prelogin=%t login=%t spawn=%t chunks=%d packets=%d", st.HostHello, st.PreLogin, st.Login, st.InWorld, st.Chunks, st.Packets)
}
