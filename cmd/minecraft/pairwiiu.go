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
	watch := fs.Bool("watch", false, "follow the paired Wii U host across saves and rejoins")
	gid := fs.Uint64("gathering", 0, "Wii U saved Peaceful superflat gathering")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *watch == (*gid != 0) || *gid > 1<<32-1 || fs.NArg() != 0 {
		return errors.New("specify either -watch or a valid Wii U -gathering ID")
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
	if !*watch {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	run := func(ctx context.Context) error {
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
		if *watch {
			worlds, err := trial.Console.Nex.Gatherings(ctx)
			if err != nil {
				return errors.New("Wii U directory unavailable")
			}
			trial.Console.Gathering = relay.PairedWiiUWorld(worlds, hp)
			if trial.Console.Gathering == 0 {
				return nil
			}
		}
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
	if !*watch {
		return run(ctx)
	}
	return watchWiiU(ctx, run, 5*time.Second)
}

// Each pass completes withdrawal and seat release before selecting a world
// again. Resolve both identities afresh, including after a host reload.
func watchWiiU(ctx context.Context, run func(context.Context) error, interval time.Duration) error {
	for ctx.Err() == nil {
		if err := run(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("paired Wii U session ended, retrying")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
	return nil
}
