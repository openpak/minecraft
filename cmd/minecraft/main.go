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
	case "pairauto":
		err = pairAuto(os.Args[2:])
	case "pairwiiu":
		err = pairWiiU(os.Args[2:])
	case "friendswitch":
		err = friendSwitch(os.Args[2:])
	case "pairswitch":
		err = pairSwitch()
	case "joinswitch":
		err = joinSwitch()
	case "switchworlds":
		err = switchWorlds()
	case "joinconsole":
		err = joinconsole()
	case "joinps3":
		err = joinps3()
	case "drain":
		err = drain()
	case "healthcheck":
		err = healthcheck()
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("usage: minecraft [serve|joinprobe|switchworlds|joinswitch|pairswitch|friendswitch|pairwiiu|pairauto|joinconsole|joinps3|drain|healthcheck|version]")
	}
	if err != nil {
		slog.Error("minecraft", "err", err)
		os.Exit(1)
	}
}
