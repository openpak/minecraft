package main

import (
	"fmt"
	"log/slog"
	"os"
)

var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "joinprobe":
		err = joinprobe()
	case "joinswitch":
		err = joinSwitch()
	case "switchworlds":
		err = switchWorlds()
	case "joinconsole":
		err = joinconsole()
	case "joinps3":
		err = joinps3()
	case "healthcheck":
		err = healthcheck()
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("usage: minecraft [serve|joinprobe|switchworlds|joinswitch|joinconsole|joinps3|healthcheck|version]")
	}
	if err != nil {
		slog.Error("minecraft", "err", err)
		os.Exit(1)
	}
}
