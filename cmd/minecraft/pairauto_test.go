package main

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/relay"
)

func TestPairAutoSwitchesHosts(t *testing.T) {
	sink := new(testListings)
	calls := 0
	a := autoPair{
		watch: switchWatch{sink: sink, host: "host", guest: 91},
		trial: relay.SwitchHostTrial{WiiUHost: 91, GuestAccount: "host", Console: relay.ConsoleJoin{PID: 92}},
		run: func(_ context.Context, s relay.SwitchHostTrial) error {
			calls++
			if s.Console.Gathering != 77 || s.Console.PID != 92 || s.WiiUHost != 91 || len(sink.removed) == 0 {
				t.Fatal("incorrect reverse handoff")
			}
			return nil
		},
	}
	b := make([]byte, 212)
	b[0], b[1], b[194], b[195] = 8, 0x81, 0x3e, 0x88
	flat := relay.Gathering{Gathering: 77, OwnerPID: 91, HostPID: 91, Participants: []uint64{91}, Max: 8, Open: true, Buffer: hex.EncodeToString(b)}
	closed := flat
	closed.Open = false
	other := flat
	other.HostPID = 99
	sw := []directory.SwitchWorld{survival()}
	step := func(nx []directory.SwitchWorld, wu ...relay.Gathering) {
		t.Helper()
		if err := a.selectWorld(t.Context(), nx, wu); err != nil {
			t.Fatal(err)
		}
	}
	step(sw, other)
	step(sw, flat)
	step(nil, closed)
	step(nil, flat, flat)
	if calls != 0 || len(sink.ads) != 1 || len(sink.removed) != 1 || sink.ads[0].ID != sink.removed[0] || sink.ads[0].Settings.Visibility != directory.Friends {
		t.Fatal("conflict or stale listing")
	}
	step(sw)
	sink.failDelete = true
	if a.selectWorld(t.Context(), nil, []relay.Gathering{flat}) == nil || calls != 0 {
		t.Fatal("handoff before withdrawal")
	}
	sink.failDelete = false
	step(nil, flat)
	step(sw)
	if calls != 1 || len(sink.ads) != 3 || sink.ads[2].ID == sink.ads[1].ID || !strings.HasPrefix(sink.ads[2].ID, "switch:42:91:") {
		t.Fatal("failed to resume paired discovery")
	}
}

func TestPairAutoConfiguration(t *testing.T) {
	t.Setenv("MINECRAFT_WIIU_ACCOUNT", "same")
	t.Setenv("MINECRAFT_SWITCH_ACCOUNT", "same")
	if err := pairAuto(nil); err == nil || !strings.Contains(err.Error(), "distinct") {
		t.Fatal(err)
	}
	if err := pairAuto([]string{"123"}); err == nil || !strings.Contains(err.Error(), "no gathering") {
		t.Fatal(err)
	}
}
