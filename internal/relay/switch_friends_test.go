package relay

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSwitchFriendAdmission(t *testing.T) {
	const listing = "switch:72:friends:0123456789abcdef"
	const bound = listing + ":44"
	ctx := context.Background()
	spec := LegSpec{HostPID: 91, JoinerPID: 92, Gathering: 44, Game: listing, SessionKey: strings.Repeat("12", 16)}
	router := &SwitchRouter{Context: ctx, Hello: make([]byte, 641)}
	r := &Relay{Bridge: router}
	if _, err := r.Register(ctx, spec); err == nil || len(r.legs) != 0 {
		t.Fatal("registered without friend checks")
	}
	checked := false
	router.AllowFriend = func(_ context.Context, game string, gid uint32, host, guest string) bool {
		checked = game == listing && gid == 44 && host == "host" && guest == "guest"
		return false
	}
	for _, game := range []string{bound, listing + ":0", "switch:72:93", "switch:72:0"} {
		bad := spec
		bad.Game = game
		if _, err := r.Register(ctx, bad); err == nil {
			t.Fatalf("registered %q", game)
		}
	}
	id, err := r.Register(ctx, spec)
	if err != nil || r.legs[id].spec.Game != bound {
		t.Fatalf("gathering binding failed: %v", err)
	}
	if router.Prepare(listing, 91, 92) == nil || router.Prepare(bound, 91, 91) == nil {
		t.Fatal("invalid route accepted")
	}
	router.Resolve = func(_ context.Context, pid uint32) (string, error) {
		return map[uint32]string{91: "host", 92: "guest"}[pid], nil
	}
	for _, name := range []string{"", "Guest"} {
		checked = false
		router.HostName = func(_ context.Context, account string, pid uint32) (string, error) {
			if account != "guest" || pid != 92 {
				t.Error("advanced past guest checks")
			}
			return name, nil
		}
		dropped := make(chan struct{})
		if _, err := router.Attach(bound, 91, 92, nil, func() { close(dropped) }); err != nil {
			t.Fatal(err)
		}
		select {
		case <-dropped:
		case <-time.After(time.Second):
			t.Fatal("guest was not dropped")
		}
		if checked != (name != "") {
			t.Fatal("incorrect social check")
		}
		deadline := time.Now().Add(time.Second)
		for {
			if _, active := router.active.Load(uint32(92)); !active {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("guest stayed reserved")
			}
			time.Sleep(time.Millisecond)
		}
	}
}
