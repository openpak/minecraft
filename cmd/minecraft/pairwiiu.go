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
	base, err := wiiUTrial(os.Getenv("MINECRAFT_TEST_HOST"), os.Getenv("MINECRAFT_TEST_GUEST"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !*watch {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	runTrial := compatibleTrials(runWiiUTrial)
	run := func(ctx context.Context) error {
		trial := base
		hp, gp, err := pairPIDs(ctx, base.HostAccount, base.GuestAccount)
		if err != nil {
			return err
		}
		trial.WiiUHost, trial.Console.PID, trial.Console.Gathering = hp, gp, uint32(*gid)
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
		return runTrial(ctx, trial)
	}
	if !*watch {
		return run(ctx)
	}
	return watchWiiU(ctx, run, 5*time.Second)
}

type trialRunner func(context.Context, relay.SwitchHostTrial) error

// Both watchers run trials serially. Never advertise a known incompatible
// gathering again in this process, even across a temporary directory outage.
func compatibleTrials(run trialRunner) trialRunner {
	rejected := make(map[uint32]bool)
	return func(ctx context.Context, trial relay.SwitchHostTrial) error {
		id := trial.Console.Gathering
		if rejected[id] {
			return nil
		}
		err := run(ctx, trial)
		if errors.Is(err, relay.ErrIncompatibleTerrain) {
			rejected[id] = true
		}
		return err
	}
}

// Each pass completes withdrawal and seat release before selecting a world
// again. Resolve both identities afresh, including after a host reload.
func watchWiiU(ctx context.Context, run func(context.Context) error, interval time.Duration) error {
	for ctx.Err() == nil {
		if err := run(ctx); err != nil && ctx.Err() == nil {
			if errors.Is(err, relay.ErrIncompatibleTerrain) {
				slog.Warn("incompatible Wii U terrain, skipping this gathering until a new world opens")
			} else {
				slog.Warn("paired session ended, retrying")
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
	return nil
}

func wiiUTrial(host, guest string) (relay.SwitchHostTrial, error) {
	get := os.Getenv
	if host == guest || host == "" || guest == "" {
		return relay.SwitchHostTrial{}, errors.New("two distinct linked test accounts required")
	}
	for _, k := range []string{"MINECRAFT_NEX_URL", "MINECRAFT_INTERNAL_KEY", "MINECRAFT_RESOLVE_URL", "MINECRAFT_RESOLVE_KEY", "MINECRAFT_LCE_TMPL_DIR", "MC_SWITCH_BRIDGE_KEY", "NX_INTERNAL_KEY"} {
		if get(k) == "" {
			return relay.SwitchHostTrial{}, fmt.Errorf("missing %s", k)
		}
	}
	local, e := netip.ParseAddrPort(get("MC_WIIU_BIND"))
	public, err := netip.ParseAddrPort(get("MINECRAFT_SERVICE_STATION"))
	if e != nil || err != nil || !local.Addr().Is4() || local.Addr().IsUnspecified() || !public.Addr().Is4() || public.Addr().IsUnspecified() || local.Port() == 0 {
		return relay.SwitchHostTrial{}, errors.New("specific IPv4 relay addresses required")
	}
	trial := relay.SwitchHostTrial{
		Console: relay.ConsoleJoin{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Nex: relay.Nex{URL: get("MINECRAFT_NEX_URL"), Key: get("MINECRAFT_INTERNAL_KEY")}, Bind: local.String(), Public: public.Addr()},
		Bind:    local.Addr(), HostAccount: host, GuestAccount: guest,
		URL: "http://127.0.0.1:22312", Key: get("MC_SWITCH_BRIDGE_KEY"),
	}
	trial.UseLocalListing(get("NX_INTERNAL_KEY"))
	return trial, nil
}

func pairPIDs(ctx context.Context, host, guest string) (uint32, uint32, error) {
	get := os.Getenv
	w := directory.WiiU{ResolveURL: get("MINECRAFT_RESOLVE_URL"), ResolveKey: get("MINECRAFT_RESOLVE_KEY")}
	hp, err := w.ResolveAccount(ctx, host)
	if err != nil {
		return 0, 0, errors.New("host Wii U identity unavailable")
	}
	gp, err := w.ResolveAccount(ctx, guest)
	if err != nil || hp == gp {
		return 0, 0, errors.New("distinct guest Wii U identity unavailable")
	}
	return hp, gp, nil
}

func runWiiUTrial(ctx context.Context, trial relay.SwitchHostTrial) error {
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
