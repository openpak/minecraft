package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"
)

// Run only on a trusted bridge after resolving both Wii U PIDs from the
// linked accounts. Keep the two private Switch listeners on loopback.
func TestWiiUHostLiveSwitchClient(t *testing.T) {
	if os.Getenv("MC_SWITCH_CLIENT_TRIAL") != "1" {
		t.Skip("live Switch client not selected")
	}
	n := func(k string) uint32 {
		v, err := strconv.ParseUint(os.Getenv(k), 10, 32)
		if err != nil || v == 0 {
			t.Fatalf("invalid %s", k)
		}
		return uint32(v)
	}
	t.Setenv("MINECRAFT_LCE_TMPL_DIR", os.Getenv("MC_WIIU_TEMPLATES"))
	ap, err := netip.ParseAddrPort(os.Getenv("MINECRAFT_SERVICE_STATION"))
	if err != nil || os.Getenv("NX_INTERNAL_KEY") == "" || os.Getenv("MC_WIIU_SUPERFLAT") != "1" {
		t.Fatal("missing trial configuration")
	}
	cj := ConsoleJoin{
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nex:       Nex{URL: os.Getenv("MINECRAFT_NEX_URL"), Key: os.Getenv("MINECRAFT_INTERNAL_KEY")},
		Gathering: n("MC_WIIU_TRIAL"), PID: n("MC_WIIU_GUEST"),
		Bind: os.Getenv("MC_WIIU_BIND"), Public: ap.Addr(), Hold: 180 * time.Second,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	client := http.Client{Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	listing := func(method string) func(context.Context, SwitchListing) error {
		return func(ctx context.Context, l SwitchListing) error {
			body, _ := json.Marshal(l)
			req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:20070/internal/minecraft/listing", bytes.NewReader(body))
			if err != nil {
				return err
			}
			req.Header.Set("X-Internal-Key", os.Getenv("NX_INTERNAL_KEY"))
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return errors.New("presence unavailable")
			}
			defer resp.Body.Close()
			if resp.StatusCode != 204 {
				return fmt.Errorf("presence HTTP %d", resp.StatusCode)
			}
			return nil
		}
	}
	trial := SwitchHostTrial{
		Console: cj, WiiUHost: n("MC_WIIU_HOST"),
		URL: "http://127.0.0.1:22312", Key: os.Getenv("MC_SWITCH_BRIDGE_KEY"),
		HostAccount: os.Getenv("MC_HOST_ACCOUNT"), GuestAccount: os.Getenv("MC_GUEST_ACCOUNT"),
		Publish: listing(http.MethodPut), Withdraw: listing(http.MethodDelete),
	}
	res, err := trial.Run(ctx)
	t.Logf("hello=%v world=%v packets=%d chunks=%d", res.HostHello, res.InWorld, res.Packets, res.Chunks)
	if err != nil {
		t.Fatal(err)
	}
	if !res.InWorld || res.Chunks == 0 {
		t.Fatal("no world entry")
	}
}
