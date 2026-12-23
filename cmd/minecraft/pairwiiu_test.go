package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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
