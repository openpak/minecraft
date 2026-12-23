package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/presence"
	"github.com/openpak/minecraft/internal/relay"
)

// Account roles are fixed by console, not by who opens the next world.
// Keep the two discovery paths serial so a single pair never advertises
// a second direction while a Wii U trial is running.
type autoPair struct {
	trial relay.SwitchHostTrial
	watch switchWatch
	run   func(context.Context, relay.SwitchHostTrial) error
}

func (a *autoPair) selectWorld(ctx context.Context, nx []directory.SwitchWorld, wu []relay.Gathering) error {
	if !slices.ContainsFunc(wu, func(g relay.Gathering) bool { return g.HostPID == uint64(a.trial.WiiUHost) }) {
		return a.watch.sync(ctx, nx, time.Now())
	}
	// A closed or incompatible native room still means the player is hosting.
	if err := a.watch.withdraw(ctx); err != nil {
		return err
	}
	trial := a.trial
	trial.Console.Gathering = relay.PairedWiiUWorld(wu, trial.WiiUHost)
	if trial.Console.Gathering == 0 || hosting(nx, trial.GuestAccount) {
		return nil
	}
	return a.run(ctx, trial)
}

func hosting(worlds []directory.SwitchWorld, account string) bool {
	return slices.ContainsFunc(worlds, func(w directory.SwitchWorld) bool { return w.Account == account })
}

func pairAuto(args []string) (err error) {
	fs := flag.NewFlagSet("pairauto", flag.ContinueOnError)
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 0 {
		return errors.New("pairauto takes no gathering or arguments")
	}
	trial, err := wiiUTrial(os.Getenv("MINECRAFT_WIIU_ACCOUNT"), os.Getenv("MINECRAFT_SWITCH_ACCOUNT"))
	if err != nil {
		return err
	}
	for _, k := range []string{"MINECRAFT_CORE_ADDRESS", "MINECRAFT_CORE_INTERNAL_KEY", "MINECRAFT_SWITCH_KEY"} {
		if os.Getenv(k) == "" {
			return fmt.Errorf("missing %s", k)
		}
	}
	pres, err := presence.Dial(os.Getenv("MINECRAFT_CORE_ADDRESS"), os.Getenv("MINECRAFT_CORE_INTERNAL_KEY"), os.Getenv("MINECRAFT_RESOLVE_URL"), os.Getenv("MINECRAFT_RESOLVE_KEY"))
	if err != nil {
		return errors.New("presence unavailable")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	key := os.Getenv("MINECRAFT_SWITCH_KEY")
	trial.GuestAvailable = func(ctx context.Context) bool {
		worlds, e := directory.SwitchWorlds(ctx, trial.URL, key)
		return e == nil && !hosting(worlds, trial.GuestAccount)
	}
	a := autoPair{trial: trial, run: runWiiUTrial}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err = errors.Join(err, a.watch.withdraw(cleanup))
	}()
	return watchWiiU(ctx, func(ctx context.Context) error {
		hp, gp, e := pairPIDs(ctx, trial.HostAccount, trial.GuestAccount)
		if e != nil {
			return errors.Join(e, a.watch.withdraw(ctx))
		}
		if a.trial.WiiUHost != hp || a.trial.Console.PID != gp {
			if e := a.watch.withdraw(ctx); e != nil {
				return e
			}
			// Discard the adapter's cached account links on a PID change.
			w := &directory.WiiU{Nex: trial.Console.Nex.URL, NexKey: trial.Console.Nex.Key, ResolveURL: pres.ResolveURL, ResolveKey: pres.ResolveKey, Presence: directory.CorePresence{Sessions: pres.Sessions}}
			if _, e := w.LinkedWiiUName(ctx, trial.GuestAccount, gp); e != nil {
				return e
			}
			a.watch = switchWatch{sink: w, host: trial.GuestAccount, guest: hp}
			a.trial.WiiUHost, a.trial.Console.PID = hp, gp
		}
		nx, e := directory.SwitchWorlds(ctx, trial.URL, key)
		if e != nil {
			return errors.Join(e, a.watch.withdraw(ctx))
		}
		wu, e := trial.Console.Nex.Gatherings(ctx)
		if e != nil || wu == nil {
			return errors.Join(errors.New("Wii U directory unavailable"), a.watch.withdraw(ctx))
		}
		return a.selectWorld(ctx, nx, wu)
	}, 5*time.Second)
}
