package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openpak/minecraft/internal/directory"
	"github.com/openpak/minecraft/internal/relay"
)

type testListings struct {
	ads                 []directory.Game
	removed             []string
	failPut, failDelete bool
	cancel              context.CancelFunc
}

func (s *testListings) Advertise(_ context.Context, g directory.Game) error {
	s.ads = append(s.ads, g)
	if s.cancel != nil {
		s.cancel()
	}
	if s.failPut {
		return errors.New("failed after write")
	}
	return nil
}
func (s *testListings) Withdraw(ctx context.Context, id string) error {
	s.removed = append(s.removed, id)
	if s.failDelete {
		return errors.New("unavailable")
	}
	return ctx.Err()
}
func survival() directory.SwitchWorld {
	b := make([]byte, 356)
	b[0], b[1], b[336], b[346], b[347] = 128, 7, 0x8d, 1, 1
	copy(b[2:], "Host")
	copy(b[39:], "Host")
	return directory.SwitchWorld{Account: "host", Gathering: 42, Max: 8, Policy: 95, Players: 1, Open: true, Version: "00110000", Buffer: hex.EncodeToString(b)}
}
func TestSwitchWatch(t *testing.T) {
	s := new(testListings)
	w := switchWatch{sink: s, host: "host", guest: 92}
	now := time.Now()
	step := func(ws ...directory.SwitchWorld) {
		t.Helper()
		if err := w.sync(t.Context(), ws, now); err != nil {
			t.Fatal(err)
		}
	}
	a := survival()
	other := a
	other.Account = "another"
	locked := a
	locked.Restricted = true
	closed := a
	closed.Open = false
	joined := a
	joined.Players = 2
	b, _ := hex.DecodeString(joined.Buffer)
	b[346] = 2
	joined.Buffer = hex.EncodeToString(b)
	step(other)
	step(a, a)
	step(locked)
	step(closed)
	step(joined)
	if len(s.ads) != 0 {
		t.Fatal("listed unavailable world")
	}
	step(other, a)
	id := w.current.ID
	router := new(relay.SwitchRouter)
	if !strings.HasPrefix(id, "switch:42:92:") || router.Prepare(id, 91, 92) != nil || router.Prepare(id, 91, 93) == nil || router.Prepare(id+"0", 91, 92) == nil || w.current.Settings.Visibility != directory.Friends {
		t.Fatal("incorrect guest restriction")
	}
	now = now.Add(29 * time.Second)
	step(a)
	if len(s.ads) != 1 {
		t.Fatal("early refresh")
	}
	now = now.Add(time.Second)
	step(a)
	if len(s.ads) != 2 || s.ads[1].ID != id {
		t.Fatal("refresh changed roster")
	}
	step(joined)
	step(joined)
	if len(s.removed) != 1 || s.removed[0] != id {
		t.Fatal("occupied listing")
	}
	step(a)
	if w.current.ID == id || w.current.ID == "" {
		t.Fatal("reused old roster")
	}
	next := a
	next.Gathering++
	s.failDelete = true
	if w.sync(t.Context(), []directory.SwitchWorld{next}, now) == nil || len(s.ads) != 3 {
		t.Fatal("advertised before withdrawal")
	}
	s.failDelete = false
	step(next)
	if len(s.ads) != 4 || w.current.Ref != "43" {
		t.Fatal("failed to follow reopened host")
	}
	step()
	if w.current.ID != "" {
		t.Fatal("stale listing")
	}
}
func TestSwitchWatchCleanup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Key") != "test" {
			t.Error("wrong header")
		}
		json.NewEncoder(rw).Encode([]directory.SwitchWorld{survival()})
	}))
	defer srv.Close()
	for _, partial := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		s := &testListings{cancel: cancel, failPut: partial}
		w := switchWatch{sink: s, host: "host", guest: 92}
		err := w.run(ctx, srv.URL, "test")
		cancel()
		if err != nil || len(s.ads) != 1 || len(s.removed) != 1 || s.removed[0] != s.ads[0].ID {
			t.Fatalf("cleanup: %v", err)
		}
	}
}

func TestSwitchFriendWatch(t *testing.T) {
	s := new(testListings)
	w := switchWatch{sink: s, host: "host"}
	nx := []directory.SwitchWorld{survival()}
	now := time.Now()
	if w.sync(t.Context(), nx, now) == nil || len(s.ads) != 0 {
		t.Fatal("missing guest widened the pair")
	}
	w.friends = true
	w.guest = 92
	if w.sync(t.Context(), nx, now) == nil {
		t.Fatal("conflicting policy")
	}
	w.guest = 0
	if err := w.sync(t.Context(), nx, now); err != nil {
		t.Fatal(err)
	}
	id := w.current.ID
	if directory.FriendWorld(id) != 42 || w.current.Settings.Visibility != directory.Friends {
		t.Fatal("expected friend listing")
	}
	if err := w.sync(t.Context(), nil, now); err != nil || len(s.removed) != 1 || s.removed[0] != id {
		t.Fatal("withdrawal", err)
	}
	if err := w.sync(t.Context(), nx, now); err != nil || id == w.current.ID {
		t.Fatal("stale generation")
	}
	t.Setenv("MINECRAFT_SWITCH_ACCOUNT", "host")
	t.Setenv("MINECRAFT_TEST_GUEST", "guest")
	if err := friendSwitch(nil); err == nil || !strings.Contains(err.Error(), "no guest") {
		t.Fatal("paired settings accepted")
	}
}
