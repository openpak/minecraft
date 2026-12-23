package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/openpak/minecraft/internal/directory"
)

type switchListings interface {
	Advertise(context.Context, directory.Game) error
	Withdraw(context.Context, string) error
}

// Only the nominated host participates. Switch worlds never
// enter the general directory, which would also mirror them to PS3.
type switchWatch struct {
	sink        switchListings
	host        string
	guest       uint32
	friends     bool
	current     directory.Game
	renewed     time.Time
	withdrawing bool
}

// Exactly one admission policy must be selected.
func (w *switchWatch) validPolicy() bool { return w.friends != (w.guest != 0) }

func (w *switchWatch) candidate(worlds []directory.SwitchWorld) directory.Game {
	var found directory.Game
	for _, world := range worlds {
		if world.Account != w.host {
			continue
		}
		if found.ID != "" {
			return directory.Game{}
		}
		game, ok := world.Game()
		if !ok || game.State != directory.Open || game.Players != 1 {
			return directory.Game{}
		}
		game.Settings.Visibility = directory.Friends
		found = game
	}
	return found
}

func (w *switchWatch) withdraw(ctx context.Context) error {
	if w.current.ID == "" {
		return nil
	}
	w.withdrawing = true
	if err := w.sink.Withdraw(ctx, w.current.ID); err != nil {
		return errors.New("Wii U listing withdrawal failed")
	}
	w.current = directory.Game{}
	w.withdrawing = false
	w.renewed = time.Time{}
	slog.Info("Switch world withdrawn from Wii U")
	return nil
}

func (w *switchWatch) sync(ctx context.Context, worlds []directory.SwitchWorld, now time.Time) error {
	if !w.validPolicy() {
		return errors.New("select exactly one Switch guest policy")
	}
	game := w.candidate(worlds)
	if w.current.ID != "" && (w.withdrawing || w.current.Ref != game.Ref) {
		if err := w.withdraw(ctx); err != nil {
			return err
		}
	}
	if game.ID == "" {
		return nil
	}
	if w.current.ID == "" {
		// A rejoin needs a fresh Wii U roster and station. Reuse this ID on
		// refresh, including retries of a partially completed advertisement.
		var generation [8]byte
		rand.Read(generation[:])
		if w.friends {
			game.ID = fmt.Sprintf("%s:friends:%x", game.ID, generation)
		} else {
			game.ID = fmt.Sprintf("%s:%d:%x", game.ID, w.guest, generation)
		}
	} else {
		game.ID = w.current.ID
		if game == w.current && !w.renewed.IsZero() && now.Sub(w.renewed) < 30*time.Second {
			return nil
		}
	}
	w.current = game
	first := w.renewed.IsZero()
	if err := w.sink.Advertise(ctx, game); err != nil {
		w.renewed = time.Time{}
		return errors.New("Wii U listing refresh failed")
	}
	w.renewed = now
	if first {
		slog.Info("Switch world listed on Wii U")
	}
	return nil
}

func (w *switchWatch) run(ctx context.Context, url, key string) (err error) {
	if url == "" || key == "" || w.host == "" || !w.validPolicy() || w.sink == nil {
		return errors.New("incomplete Switch discovery settings")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err = errors.Join(err, w.withdraw(cleanup))
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		worlds, readErr := directory.SwitchWorlds(ctx, url, key)
		if ctx.Err() != nil {
			break
		}
		if readErr != nil {
			// Never keep a room discoverable when its access policy is unknown.
			worlds = nil
			slog.Warn("Switch world lookup unavailable")
		}
		step, cancel := context.WithTimeout(ctx, 15*time.Second)
		e := w.sync(step, worlds, time.Now())
		cancel()
		if e != nil {
			slog.Warn("Switch discovery", "error", e)
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return nil
}
