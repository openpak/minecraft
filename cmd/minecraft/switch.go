package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"

	"github.com/openpak/minecraft/internal/directory"
)

// Report shape only. Even a matching header does not prove compatibility.
func switchWorlds() error {
	worlds, err := directory.SwitchWorlds(context.Background(), os.Getenv("MINECRAFT_SWITCH_NEX_URL"), os.Getenv("MINECRAFT_SWITCH_KEY"))
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	for _, w := range worlds {
		buf, _ := hex.DecodeString(w.Buffer)
		_, _, matches := (directory.WiiUCodec{}).Settings(buf)
		if err := out.Encode(map[string]any{
			"gathering": w.Gathering, "players": w.Players, "max_participants": w.Max,
			"open": w.Open, "restricted": w.Restricted, "policy": w.Policy,
			"title_version": w.Version, "buffer_bytes": len(buf), "wiiu_length_and_version": matches,
		}); err != nil {
			return err
		}
	}
	return nil
}
