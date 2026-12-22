package directory

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSwitchWorlds(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`[{"gathering":3,"host_account":"acct","players":2,"max_participants":8,"open":true,"policy":1,"restricted":true,"title_version":"v","application_buffer":"00ab"}]`, true},
		{`[]`, true}, {`null`, false}, {`[{"gathering":2,"host_pid":3,"participants":[3]}]`, false},
		{`[{"gathering":2,"host_account":"acct","players":1,"application_buffer":"zz"}]`, false},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/internal/minecraft/gatherings" || r.Header.Get("X-Internal-Key") != "test" {
				t.Error("wrong request")
			}
			fmt.Fprint(w, tc.body)
		}))
		rows, err := SwitchWorlds(context.Background(), s.URL+"/", "test")
		s.Close()
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.body, err)
		}
		if tc.valid && tc.body != "[]" && (len(rows) != 1 || rows[0].Buffer != "00ab" || !rows[0].Restricted || rows[0].Policy != 1 || rows[0].Account != "acct") {
			t.Fatal(rows)
		}
	}
}

func TestNativeVisibility(t *testing.T) {
	for _, tc := range []struct {
		platform     Platform
		version      string
		size, offset int
		prefix       [2]byte
	}{
		{"switch", "00110000", 356, 336, [2]byte{0x80, 0x07}},
		{"wiiu", "", 212, 195, [2]byte{0x08, 0x81}},
	} {
		buf := make([]byte, tc.size)
		copy(buf, tc.prefix[:])
		for flags, want := range map[byte]string{0x89: Friends, 0x8d: FriendsOfFriend, 0x8f: "unknown", 0: "unknown"} {
			buf[tc.offset] = flags
			if got := NativeVisibility(tc.platform, tc.version, buf); got != want {
				t.Errorf("%s flag %x got %s want %s", tc.platform, flags, got, want)
			}
		}
		buf[tc.offset] = 0x8d
		if tc.platform == "switch" && NativeVisibility("switch", "unknown", buf) != "unknown" {
			t.Fatal("unmeasured update")
		}
		for _, bad := range [][]byte{nil, buf[:tc.size-1], append(buf, 0), make([]byte, tc.size)} {
			if NativeVisibility(tc.platform, tc.version, bad) != "unknown" {
				t.Fatal("bad layout accepted")
			}
		}
	}
}

func TestSwitchSurvivalWorld(t *testing.T) {
	b := make([]byte, 356)
	copy(b, []byte{0x80, 7})
	for _, i := range []int{2, 39} {
		copy(b[i:], "0123456789ABCDEF")
	}
	b[336], b[346], b[347] = 0x89, 1, 1
	w := SwitchWorld{Gathering: 42, Account: "account", Open: true, Policy: 95, Max: 8, Players: 1, Version: "00110000"}
	read := func() (Game, bool) { w.Buffer = hex.EncodeToString(b); return w.Game() }
	for _, n := range []int{1, 2, 1, 2} {
		b[346], w.Players = byte(n), n
		g, ok := read()
		if !ok || g.ID != "switch:42" || g.HostAcct != "account" || g.Settings.HostName != "0123456789ABCDEF" || g.Settings.Visibility != Friends || g.Players != n || g.State != Open {
			t.Fatalf("bad snapshot %+v", g)
		}
	}
	b[336] = 0x8d
	w.Open = false
	if g, ok := read(); !ok || g.State != Closed || g.Settings.Visibility != FriendsOfFriend {
		t.Fatal(g)
	}
	w.Open = true
	for _, i := range []int{0, 39, 336, 346, 347} {
		original := b[i]
		b[i] = 0
		if _, ok := read(); ok {
			t.Errorf("accepted invalid field at %d", i)
		}
		b[i] = original
	}
	b[346], w.Players = 8, 8
	if g, ok := read(); !ok || g.State != Closed {
		t.Fatal("full world must be closed")
	}
	w.Players = 7
	if _, ok := read(); ok {
		t.Fatal("stale count")
	}
	w.Players = 8
	w.Restricted = true
	if _, ok := read(); ok {
		t.Fatal("restricted world")
	}
	w.Restricted = false
	w.Policy = 0
	if _, ok := read(); ok {
		t.Fatal("unknown policy")
	}
}
