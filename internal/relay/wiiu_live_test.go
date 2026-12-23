package relay

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/lcechunk"
)

// Only for an explicitly selected disposable Wii U world and two linked
// test accounts. The Switch guest runs in process without a public listing.
func TestWiiUHostLiveSwitchSeat(t *testing.T) {
	if os.Getenv("MC_WIIU_TRIAL") == "" {
		t.Skip("live Wii U trial not selected")
	}
	number := func(key string) uint32 {
		n, err := strconv.ParseUint(os.Getenv(key), 10, 32)
		if err != nil || n == 0 {
			t.Fatalf("invalid %s", key)
		}
		return uint32(n)
	}
	t.Setenv("MINECRAFT_LCE_TMPL_DIR", os.Getenv("MC_WIIU_TEMPLATES"))
	for _, file := range []string{"hello_fe.bin", "login_client.bin"} {
		if _, err := os.Stat(os.Getenv("MC_WIIU_TEMPLATES") + "/" + file); err != nil {
			t.Fatal("missing client templates")
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ap, err := netip.ParseAddrPort(os.Getenv("MINECRAFT_SERVICE_STATION"))
	if err != nil {
		t.Fatal("missing or invalid station")
	}
	cj := ConsoleJoin{
		Log: log, Nex: Nex{URL: os.Getenv("MINECRAFT_NEX_URL"), Key: os.Getenv("MINECRAFT_INTERNAL_KEY")},
		Gathering: number("MC_WIIU_TRIAL"), PID: number("MC_WIIU_GUEST"),
		Bind: os.Getenv("MC_WIIU_BIND"), Public: ap.Addr(), Hold: 30 * time.Second,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	in := make(chan []byte, 1024)
	guest := &lce.Client{Name: "BridgeTest", SwitchPID: 1 << 45, Log: log, Send: func(b []byte) {
		select {
		case in <- b:
		case <-ctx.Done():
		default:
			cancel()
		}
	}}
	guest.Start()
	defer guest.Stop()
	var buffers [3][]byte
	columns, air := 0, 0
	var first, last time.Time
	receive := func(msg []byte) {
		guest.OnGame(msg)
		if len(msg) < 3 || msg[0] != 0 || msg[1] < 1 || msg[1] > 2 {
			return
		}
		ch := msg[1]
		packets, rest, err := walk.Walk(append(buffers[ch], msg[2:]...), walk.Switch)
		if err != nil {
			t.Fatal("invalid Switch stream")
		}
		buffers[ch] = rest
		for _, p := range packets {
			if first.IsZero() {
				first = time.Now()
			}
			last = time.Now()
			switch p.ID {
			case 0x33:
				if _, err := lcechunk.SwitchColumn(p.Raw); err != nil {
					t.Fatal(err)
				}
				columns++
			case 0x35:
				if binary.BigEndian.Uint16(p.Raw[9:]) == 0 {
					air++
				}
			}
		}
	}
	res, err := cj.RunSwitch(ctx, SwitchSeat{
		Superflat: os.Getenv("MC_WIIU_SUPERFLAT") == "1", WiiUHost: number("MC_WIIU_HOST"), Host: 1 << 44, Guest: guest.SwitchPID,
		Settings: [6]byte{0, 192, 0, 0, 0, 6}, Incoming: in, Send: receive,
	})
	t.Logf("decoded=%d air_changes=%d active=%s", columns, air, last.Sub(first).Round(time.Millisecond))
	st := guest.Stats()
	t.Logf("mesh=%t hello=%t prelogin=%t login=%t spawn=%t packets=%d columns=%d held=%s", res.Meshed > 0, st.HostHello, st.PreLogin, st.Login, st.InWorld, st.Packets, res.Chunks, res.Held.Round(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if columns != res.Chunks || last.Sub(first) < 20*time.Second || !st.InWorld || !st.Login || st.StreamError != nil || res.Chunks < 100 || res.Held < cj.Hold {
		t.Fatal("incomplete trial")
	}
}
