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
	if host == "" || guest == "" || host == guest {
		return errors.New("missing pairing settings")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w, e := switchPublisher()
	if e != nil {
		return e
	}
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

func switchPublisher() (*directory.WiiU, error) {
	w := &directory.WiiU{Nex: os.Getenv("MINECRAFT_NEX_URL"), NexKey: os.Getenv("MINECRAFT_INTERNAL_KEY"), ResolveURL: os.Getenv("MINECRAFT_RESOLVE_URL"), ResolveKey: os.Getenv("MINECRAFT_RESOLVE_KEY")}
	if w.Nex == "" || w.NexKey == "" || w.ResolveURL == "" || w.ResolveKey == "" || os.Getenv("MINECRAFT_CORE_ADDRESS") == "" || os.Getenv("MINECRAFT_CORE_INTERNAL_KEY") == "" {
		return nil, errors.New("missing pairing settings")
	}
	pres, e := presence.Dial(os.Getenv("MINECRAFT_CORE_ADDRESS"), os.Getenv("MINECRAFT_CORE_INTERNAL_KEY"), w.ResolveURL, w.ResolveKey)
	if e != nil {
		return nil, errors.New("presence unavailable")
	}
	w.Presence = directory.CorePresence{Sessions: pres.Sessions}
	return w, nil
}

// friendSwitch is deliberately separate from pairswitch. An absent guest
// setting must never widen an existing pairing.
func friendSwitch(args []string) error {
	fs := flag.NewFlagSet("friendswitch", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	host := os.Getenv("MINECRAFT_SWITCH_ACCOUNT")
	if fs.NArg() != 0 || host == "" || os.Getenv("MINECRAFT_TEST_GUEST") != "" || os.Getenv("MINECRAFT_WIIU_ACCOUNT") != "" {
		return errors.New("friendswitch requires one Switch host and no guest configuration")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w, err := switchPublisher()
	if err != nil {
		return err
	}
	pid, err := w.ResolveAccount(ctx, host)
	if err != nil {
		return errors.New("missing Wii U host identity")
	}
	if _, err = w.LinkedWiiUName(ctx, host, pid); err != nil {
		return err
	}
	watcher := switchWatch{host: host, friends: true, sink: w}
	return watcher.run(ctx, os.Getenv("MINECRAFT_SWITCH_NEX_URL"), os.Getenv("MINECRAFT_SWITCH_KEY"))
}
