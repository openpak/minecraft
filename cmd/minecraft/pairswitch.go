package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/presence"
)

// pairSwitch advertises one controlled test world to Wii U.
// The directory never mirrors arbitrary Switch worlds to other services.
func pairSwitch() (err error) {
	fs := flag.NewFlagSet("pairswitch", flag.ContinueOnError)
	watch := fs.Bool("watch", false, "follow the configured Switch host until stopped")
	gid := fs.Uint64("gathering", 0, "Switch test gathering")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}
	if *watch == (*gid != 0) || fs.NArg() != 0 || *gid > 1<<32-1 {
		return errors.New("specify either -watch or a valid -gathering ID")
	}
	host, guest := os.Getenv("MINECRAFT_TEST_HOST"), os.Getenv("MINECRAFT_TEST_GUEST")
	w := &directory.WiiU{Nex: os.Getenv("MINECRAFT_NEX_URL"), NexKey: os.Getenv("MINECRAFT_INTERNAL_KEY"), ResolveURL: os.Getenv("MINECRAFT_RESOLVE_URL"), ResolveKey: os.Getenv("MINECRAFT_RESOLVE_KEY")}
	if host == "" || guest == "" || host == guest || w.Nex == "" || w.NexKey == "" || w.ResolveURL == "" || w.ResolveKey == "" || os.Getenv("MINECRAFT_CORE_ADDRESS") == "" || os.Getenv("MINECRAFT_CORE_INTERNAL_KEY") == "" {
		return errors.New("missing pairing settings")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pres, e := presence.Dial(os.Getenv("MINECRAFT_CORE_ADDRESS"), os.Getenv("MINECRAFT_CORE_INTERNAL_KEY"), w.ResolveURL, w.ResolveKey)
	if e != nil {
		return errors.New("presence unavailable")
	}
	w.Presence = directory.CorePresence{Sessions: pres.Sessions}
	pid, e := w.ResolveAccount(ctx, guest)
	if e != nil {
		return errors.New("guest has no Wii U account")
	}
	if *watch {
		watcher := switchWatch{sink: w, host: host, guest: pid}
		return watcher.run(ctx, os.Getenv("MINECRAFT_SWITCH_NEX_URL"), os.Getenv("MINECRAFT_SWITCH_KEY"))
	}
	id := fmt.Sprintf("switch:%d:%d", *gid, pid)
	worlds, e := directory.SwitchWorlds(ctx, os.Getenv("MINECRAFT_SWITCH_NEX_URL"), os.Getenv("MINECRAFT_SWITCH_KEY"))
	if e != nil {
		return errors.New("cannot read Switch worlds")
	}
	for _, world := range worlds {
		if uint64(world.Gathering) != *gid || world.Account != host {
			continue
		}
		game, ok := world.Game()
		if !ok || game.State != directory.Open || game.Players != 1 {
			break
		}
		game.ID = id
		game.Settings.Visibility = directory.Friends
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if w.Withdraw(cleanup, id) != nil {
				err = errors.Join(err, errors.New("could not withdraw Wii U test listing"))
			}
		}()
		if w.Advertise(ctx, game) != nil {
			return errors.New("failed to publish test listing")
		}
		fmt.Println("Wii U test listing active")
		select {
		case <-ctx.Done():
		case <-time.After(80 * time.Second):
		}
		return nil
	}
	return errors.New("test world unavailable")
}
