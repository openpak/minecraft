package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"sync/atomic"
	"time"

	"github.com/openpak/minecraft/internal/pia5"
	"github.com/openpak/minecraft/internal/relay"
)

func joinSwitch() error {
	fs := flag.NewFlagSet("joinswitch", flag.ContinueOnError)
	gid := fs.Uint64("gathering", 0, "test host gathering ID")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}
	ap, err := netip.ParseAddrPort(os.Getenv("MINECRAFT_SERVICE_STATION"))
	if err != nil || *gid == 0 || *gid > 1<<32-1 {
		return errors.New("set MINECRAFT_SERVICE_STATION and -gathering")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var received, decoded atomic.Int64
	var connected bool
	defer func() { fmt.Printf("datagrams=%d decoded=%d\n", received.Load(), decoded.Load()) }()
	s := relay.SwitchGuest{
		URL: os.Getenv("MINECRAFT_SWITCH_NEX_URL"), Key: os.Getenv("MINECRAFT_INTERNAL_KEY"),
		HostAccount: os.Getenv("MINECRAFT_TEST_HOST"), GuestAccount: os.Getenv("MINECRAFT_TEST_GUEST"),
		Public: ap.Addr(), Gathering: uint32(*gid),
		OnDatagram: func(n int, ok bool) {
			if received.Add(1) == 1 {
				fmt.Println("first datagram bytes", n)
			}
			if ok {
				decoded.Add(1)
			}
		},
		Debug: func(proto, port uint8, n int) {
			if decoded.Load() <= 8 {
				fmt.Printf("protocol=%02x port=%d bytes=%d\n", proto, port, n)
			}
		},
		OnJoined: func(*pia5.Joiner) { connected = true; fmt.Println("station mesh connected"); cancel() },
	}
	if bind := os.Getenv("MINECRAFT_RELAY_ADDR"); bind != "" {
		local, e := netip.ParseAddrPort(bind)
		if e != nil {
			return errors.New("invalid MINECRAFT_RELAY_ADDR")
		}
		s.Bind = local.Addr()
	}
	err = s.Run(ctx)
	if err == context.Canceled && connected {
		return nil
	}
	return err
}
