package directory

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SwitchWorld is a native snapshot. Keep it separate from Game until the
// Switch visibility rules and the gameplay transport are verified.
type SwitchWorld struct {
	Gathering  uint32 `json:"gathering"`
	Account    string `json:"host_account"`
	Players    int    `json:"players"`
	Max        uint16 `json:"max_participants"`
	Open       bool   `json:"open"`
	Policy     uint32 `json:"policy"`
	Restricted bool   `json:"restricted"`
	Version    string `json:"title_version"`
	Buffer     string `json:"application_buffer"`
}

// SwitchWorlds reads only the Nintendo Switch Edition listener. Never forward
// the internal header to a redirect target.
func SwitchWorlds(ctx context.Context, base, key string) ([]SwitchWorld, error) {
	if base == "" || key == "" {
		return nil, fmt.Errorf("set MINECRAFT_SWITCH_NEX_URL and MINECRAFT_SWITCH_KEY")
	}
	c := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var rows []SwitchWorld
	err := callJSON(ctx, c, "GET", strings.TrimRight(base, "/")+"/internal/minecraft/gatherings", "", nil, &rows, "X-Internal-Key", key)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, fmt.Errorf("missing Switch world list")
	}
	for _, w := range rows {
		if w.Gathering == 0 || w.Account == "" || w.Players < 1 {
			return nil, fmt.Errorf("invalid Switch host record")
		}
		if _, err := hex.DecodeString(w.Buffer); err != nil {
			return nil, fmt.Errorf("invalid Switch application buffer for gathering %d", w.Gathering)
		}
	}
	return rows, nil
}

// NativeVisibility reports the observed in-game toggle for survival worlds.
// Unknown layouts and flag combinations must never imply permission to join.
func NativeVisibility(platform Platform, version string, b []byte) string {
	var flags byte
	switch platform {
	case "switch":
		if version != "00110000" || len(b) != 356 || b[0] != 0x80 || b[1] != 0x07 {
			return "unknown"
		}
		flags = b[336]
	case "wiiu":
		if len(b) != wiiuBufLen || b[0] != 0x08 || b[1] != 0x81 {
			return "unknown"
		}
		flags = b[wiiuVis]
	default:
		return "unknown"
	}
	switch flags {
	case 0x89:
		return Friends
	case 0x8d:
		return FriendsOfFriend
	default:
		return "unknown"
	}
}

// Game decodes a stable Switch survival listing for comparison. The service
// account comes from the authenticated listener, never from a display name.
// A client can update its buffer after the participant list changes.
func (w SwitchWorld) Game() (Game, bool) {
	buf, err := hex.DecodeString(w.Buffer)
	if err != nil || w.Gathering == 0 || w.Account == "" || w.Restricted || w.Policy != 95 || w.Max != 8 || w.Players < 1 || w.Players > int(w.Max) {
		return Game{}, false
	}
	vis := NativeVisibility("switch", w.Version, buf)
	if vis == "unknown" || buf[347] != 1 || int(buf[346]) != w.Players {
		return Game{}, false
	}
	host := cstr(buf[2:18])
	if host == "" || host != cstr(buf[39:55]) {
		return Game{}, false
	}
	for _, r := range host {
		if r < 0x20 || r > 0x7e {
			return Game{}, false
		}
	}
	ref := fmt.Sprint(w.Gathering)
	g := Game{ID: "switch:" + ref, Platform: "switch", Ref: ref, HostAcct: w.Account,
		Settings: Settings{HostName: host, Visibility: vis},
		Players:  w.Players, MaxPlayers: int(w.Max), State: Closed}
	if w.Open && w.Players < int(w.Max) {
		g.State = Open
	}
	return g, true
}
