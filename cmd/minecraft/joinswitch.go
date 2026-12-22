package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"sync/atomic"
	"time"

	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
	"github.com/openpak/minecraft/internal/lcechunk"
	"github.com/openpak/minecraft/internal/pia5"
	"github.com/openpak/minecraft/internal/relay"
)

func joinSwitch() error {
	fs := flag.NewFlagSet("joinswitch", flag.ContinueOnError)
	want := fs.Uint("chunks", 0, "log in and verify this many Wii U column conversions")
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
	var client atomic.Pointer[lce.Client]
	var columns []byte
	var converted uint
	var success atomic.Bool
	var failure error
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
		OnJoined: func(j *pia5.Joiner) {
			fmt.Println("station mesh connected")
			if *want == 0 {
				success.Store(true)
				cancel()
				return
			}
			c := &lce.Client{Name: "BridgeTest", SwitchPID: j.PID, Send: j.SendGame, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			client.Store(c)
			c.Start()
		},
		OnGame: func(msg []byte) {
			c := client.Load()
			if c == nil || ctx.Err() != nil {
				return
			}
			c.OnGame(msg)
			if len(msg) > 2 && msg[0] == 0 && msg[1] == 2 {
				columns = append(columns, msg[2:]...)
				if len(columns) > 1<<20 {
					failure = errors.New("oversized chunk")
					cancel()
					return
				}
				packets, rest, err := walk.Walk(columns, walk.Switch)
				if err != nil {
					failure = err
					cancel()
					return
				}
				columns = rest
				for _, p := range packets {
					if p.ID != 0x33 {
						continue
					}
					out, err := lcechunk.SwitchToWiiU(p.Raw)
					if err != nil {
						failure = err
						cancel()
						return
					}
					if _, err = lcechunk.Unpack(out[19:]); err != nil {
						failure = err
						cancel()
						return
					}
					converted++
				}
			}
			st := c.Stats()
			if st.Login && st.InWorld && converted >= *want {
				success.Store(true)
				cancel()
			}
		},
	}
	if bind := os.Getenv("MINECRAFT_RELAY_ADDR"); bind != "" {
		local, e := netip.ParseAddrPort(bind)
		if e != nil {
			return errors.New("invalid MINECRAFT_RELAY_ADDR")
		}
		s.Bind = local.Addr()
	}
	err = s.Run(ctx)
	if c := client.Load(); c != nil {
		c.Stop()
		st := c.Stats()
		fmt.Printf("login=%t spawn=%t converted=%d packets=%d\n", st.Login, st.InWorld, converted, st.Packets)
	}
	if failure != nil {
		return errors.Join(failure, err)
	}
	if err == context.Canceled && success.Load() {
		return nil
	}
	return err
}
