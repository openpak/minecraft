package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/openpak/minecraft/internal/directory"
)

// Report shape only. Even a matching header does not prove compatibility.
func switchWorlds() error {
	fs := flag.NewFlagSet("switchworlds", flag.ContinueOnError)
	paired := fs.Bool("with-wiiu", false, "also read the Wii U listener")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}
	worlds, err := directory.SwitchWorlds(context.Background(), os.Getenv("MINECRAFT_SWITCH_NEX_URL"), os.Getenv("MINECRAFT_SWITCH_KEY"))
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	if *paired {
		w := directory.WiiU{Nex: os.Getenv("MINECRAFT_NEX_URL"), NexKey: os.Getenv("MINECRAFT_INTERNAL_KEY")}
		if w.Nex == "" || w.NexKey == "" {
			return fmt.Errorf("set MINECRAFT_NEX_URL and MINECRAFT_INTERNAL_KEY")
		}
		rows, err := w.Gatherings(context.Background())
		if err != nil {
			return err
		}
		for _, g := range rows {
			b, err := hex.DecodeString(g.Buffer)
			if err != nil {
				return fmt.Errorf("invalid Wii U buffer for gathering %d", g.Gathering)
			}
			if err := out.Encode(map[string]any{
				"platform": "wiiu", "gathering": g.Gathering, "players": len(g.Participants), "max_participants": g.Max, "open": g.Open,
				"buffer_bytes": len(b), "visibility": directory.NativeVisibility("wiiu", "", b),
			}); err != nil {
				return err
			}
		}
	}
	for _, w := range worlds {
		buf, _ := hex.DecodeString(w.Buffer)
		_, mapped := w.Game()
		_, _, matches := (directory.WiiUCodec{}).Settings(buf)
		if err := out.Encode(map[string]any{
			"platform": "switch", "mapped": mapped, "visibility": directory.NativeVisibility("switch", w.Version, buf),
			"gathering": w.Gathering, "players": w.Players, "max_participants": w.Max,
			"open": w.Open, "restricted": w.Restricted, "policy": w.Policy,
			"title_version": w.Version, "buffer_bytes": len(buf), "wiiu_length_and_version": matches,
		}); err != nil {
			return err
		}
	}
	return nil
}
