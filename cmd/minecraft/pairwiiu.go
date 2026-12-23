package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/relay"
)

// pairWiiU serves one private Switch guest for one saved Wii U test world.
func pairWiiU(args []string) error {
	fs := flag.NewFlagSet("pairwiiu", flag.ContinueOnError)
	gid := fs.Uint64("gathering", 0, "Wii U saved Peaceful superflat gathering")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *gid == 0 || *gid > 1<<32-1 || fs.NArg() != 0 {
		return errors.New("specify one valid Wii U -gathering ID")
	}
	get := os.Getenv
	host, guest := get("MINECRAFT_TEST_HOST"), get("MINECRAFT_TEST_GUEST")
	if host == guest || host == "" || guest == "" {
		return errors.New("two distinct linked test accounts required")
	}
	for _, k := range []string{"MINECRAFT_NEX_URL", "MINECRAFT_INTERNAL_KEY", "MINECRAFT_RESOLVE_URL", "MINECRAFT_RESOLVE_KEY", "MINECRAFT_LCE_TMPL_DIR", "MC_SWITCH_BRIDGE_KEY", "NX_INTERNAL_KEY"} {
		if get(k) == "" {
			return fmt.Errorf("missing %s", k)
		}
	}
	local, e := netip.ParseAddrPort(get("MC_WIIU_BIND"))
	public, err := netip.ParseAddrPort(get("MINECRAFT_SERVICE_STATION"))
	if e != nil || err != nil || !local.Addr().Is4() || local.Addr().IsUnspecified() || !public.Addr().Is4() || public.Addr().IsUnspecified() || local.Port() == 0 {
		return errors.New("specific IPv4 relay addresses required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	w := directory.WiiU{ResolveURL: get("MINECRAFT_RESOLVE_URL"), ResolveKey: get("MINECRAFT_RESOLVE_KEY")}
	hp, err := w.ResolveAccount(ctx, host)
	if err != nil {
		return errors.New("host Wii U identity unavailable")
	}
	gp, err := w.ResolveAccount(ctx, guest)
	if err != nil || hp == gp {
		return errors.New("distinct guest Wii U identity unavailable")
	}
	trial := relay.SwitchHostTrial{
		Console: relay.ConsoleJoin{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Nex: relay.Nex{URL: get("MINECRAFT_NEX_URL"), Key: get("MINECRAFT_INTERNAL_KEY")}, Gathering: uint32(*gid), PID: gp, Bind: local.String(), Public: public.Addr()},
		Bind:    local.Addr(), WiiUHost: hp, HostAccount: host, GuestAccount: guest,
		URL: "http://127.0.0.1:22312", Key: get("MC_SWITCH_BRIDGE_KEY"),
	}
	trial.UseLocalListing(get("NX_INTERNAL_KEY"))
	res, err := trial.Run(ctx)
	fmt.Printf("world=%t packets=%d columns=%d\n", res.InWorld, res.Packets, res.Chunks)
	if err != nil {
		return fmt.Errorf("paired Wii U trial: %w", err)
	}
	if !res.InWorld || res.Chunks == 0 {
		return errors.New("guest left before terrain delivery")
	}
	return nil
}
