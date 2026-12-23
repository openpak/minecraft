package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/relay"
)

func TestPairWiiURejectsInvalidConfiguration(t *testing.T) {
	t.Setenv("MINECRAFT_TEST_HOST", "host")
	t.Setenv("MINECRAFT_TEST_GUEST", "host")
	for _, args := range [][]string{nil, {"-gathering", "0"}, {"-gathering", "4294967296"}, {"-gathering", "3", "extra"}} {
		if err := pairWiiU(args); err == nil || !strings.Contains(err.Error(), "gathering") {
			t.Fatalf("accepted invalid gathering %v: %v", args, err)
		}
	}
	args := []string{"-gathering", "3"}
	if err := pairWiiU(args); err == nil || !strings.Contains(err.Error(), "distinct") {
		t.Fatal("same account", err)
	}
	t.Setenv("MINECRAFT_TEST_GUEST", "guest")
	t.Setenv("MINECRAFT_NEX_URL", "")
	if err := pairWiiU(args); err == nil || !strings.Contains(err.Error(), "MINECRAFT_NEX_URL") {
		t.Fatal("missing service", err)
	}
}

func TestWatchWiiURetryAndStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err := watchWiiU(ctx, func(context.Context) error {
		calls++
		switch calls {
		case 1:
			return errors.New("directory offline")
		case 2:
			return nil
		case 3:
			cancel()
		default:
			t.Fatal("ran again after cancellation")
		}
		return nil
	}, time.Millisecond)
	if err != nil || calls != 3 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	if err := pairWiiU([]string{"-watch", "-gathering", "5"}); err == nil || !strings.Contains(err.Error(), "either") {
		t.Fatal("ambiguous selection", err)
	}
}

func TestPairSkipIncompatibleGathering(t *testing.T) {
	calls := 0
	run := compatibleTrials(func(ctx context.Context, trial relay.SwitchHostTrial) error {
		calls++
		switch calls {
		case 1:
			return errors.New("network")
		case 2:
			return errors.Join(relay.ErrIncompatibleTerrain, errors.New("cleanup"))
		}
		return nil
	})
	var trial relay.SwitchHostTrial
	for _, step := range []struct {
		id    uint32
		calls int
		fail  bool
	}{{9, 1, true}, {9, 2, true}, {9, 2, false}, {10, 3, false}, {9, 3, false}, {10, 4, false}} {
		trial.Console.Gathering = step.id
		if err := run(t.Context(), trial); calls != step.calls || (err != nil) != step.fail {
			t.Fatalf("world %d calls %d, err=%v", step.id, calls, err)
		}
	}
}
