package relay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/openpak/minecraft/internal/lce"
	"github.com/openpak/minecraft/internal/lce/walk"
)

// SwitchSeat is a single already-authorized guest. The caller supplies both
// linked identities, never PID values from the game payload.
type SwitchSeat struct {
	Superflat   bool
	WiiUHost    uint32
	Host, Guest uint64
	Settings    [6]byte
	Incoming    <-chan []byte
	Send        func([]byte)
}

type wiiUHostSession struct {
	linkedName    string
	seat          SwitchSeat
	client        lce.Client
	world         walk.WiiUHostToSwitch
	buffers       [3][]byte
	stats         lce.ClientStats
	guestID       [32]byte
	asked, logged bool
	left          bool
}

func (s *wiiUHostSession) guest(b []byte) error {
	if s.client.Name == "" {
		if len(b) != 857 || b[0] != 0xfe || binary.LittleEndian.Uint32(b[1:]) != 1 || binary.LittleEndian.Uint64(b[25:]) != s.seat.Guest {
			return errors.New("expected paired single Switch guest")
		}
		name := s.linkedName
		if name == "" {
			return errors.New("empty Switch name")
		}
		s.client.Name = name
		copy(s.guestID[:], b[9:41])
		hello := s.client.Hello()
		s.world.IDs.Pair(hello[5:25], s.guestID[:])
		s.client.Send(hello)
		return nil
	}
	if len(b) == 2 && b[0] == 0 && b[1] == 3 {
		s.client.Send(b)
		return nil
	}
	if !s.stats.HostHello || len(b) < 3 || b[0] != 0 || b[1] != 1 {
		return errors.New("unexpected Switch guest channel")
	}
	return s.stream(0, b[2:])
}

func (s *wiiUHostSession) host(b []byte) error {
	if !s.stats.HostHello {
		if s.client.Name == "" || len(b) != 641 || b[0] != 0xff || binary.BigEndian.Uint32(b[29:]) != s.client.HostPID || binary.BigEndian.Uint32(b[109:]) != s.client.PID {
			return errors.New("unexpected Wii U roster")
		}
		s.stats.HostName = switchName(b[33:49])
		roster := make([]byte, 1793)
		roster[0] = 0xff
		id := lce.SwitchUID(s.seat.Host)
		id[24] = 0x61 // Host roster flags differ from the pre-login UID.
		copy(roster[1:], id[:])
		copy(roster[225:], s.guestID[:])
		// The station PID also follows each 32-byte player UID.
		binary.LittleEndian.PutUint64(roster[33:], s.seat.Host)
		binary.LittleEndian.PutUint64(roster[257:], s.seat.Guest)
		roster[222], roster[445] = 16, 1
		lce.PutSwitchPlayerName(roster[41:57], roster[77:141], s.stats.HostName)
		lce.PutSwitchPlayerName(roster[265:281], roster[301:365], s.client.Name)
		s.stats.HostHello = true
		s.seat.Send(roster)
		return nil
	}
	if len(b) == 2 && b[0] == 0 && b[1] == 3 {
		s.seat.Send(b)
		return nil
	}
	if len(b) < 3 || b[0] != 0 || (b[1] != 1 && b[1] != 2) {
		return errors.New("unexpected Wii U host channel")
	}
	return s.stream(int(b[1]), b[2:])
}

func (s *wiiUHostSession) stream(ch int, fragment []byte) error {
	if len(s.buffers[ch])+len(fragment) > 1<<20 {
		return errors.New("oversized game packet")
	}
	b := append(s.buffers[ch], fragment...)
	for len(b) > 0 {
		var p walk.Packet
		var err error
		if ch == 0 {
			p, err = walk.Next(b, walk.Switch)
		} else {
			p, err = walk.Next(b, walk.WiiU)
		}
		if errors.Is(err, walk.ErrShort) {
			break
		}
		if err != nil {
			return err
		}
		var out []byte
		if ch == 0 {
			out, err = s.toHost(p)
		} else {
			out, err = s.toGuest(p)
		}
		if err != nil {
			return fmt.Errorf("channel %d packet %02x: %w", ch, p.ID, err)
		}
		send, channel := s.seat.Send, byte(ch)
		if ch == 0 {
			send, channel = s.client.Send, 1
		}
		for len(out) > 0 {
			n := min(len(out), 5120)
			send(append([]byte{0, channel}, out[:n]...))
			out = out[n:]
		}
		if s.left {
			return nil
		}
		b = b[len(p.Raw):]
	}
	s.buffers[ch] = b
	return nil
}

func (s *wiiUHostSession) toHost(p walk.Packet) ([]byte, error) {
	switch p.ID {
	case 0xe8:
		if s.asked || binary.BigEndian.Uint16(p.Raw[1:]) != walk.Switch.NetVersion() {
			return nil, walk.ErrBad
		}
		s.asked = true
		return s.client.PreLogin(), nil
	case 1:
		if !s.stats.PreLogin || s.logged {
			return nil, walk.ErrBad
		}
		login := s.client.LoginPacket()
		w, err := walk.Next(login, walk.WiiU)
		if err != nil {
			return nil, err
		}
		for _, i := range w.UIDs {
			s.world.IDs.Pair(login[i:i+20], s.guestID[:])
		}
		s.logged = true
		return login, nil
	case 0xe2:
		return p.Raw, nil
	case 0xff:
		s.left = true
		return p.Raw, nil
	case 0x66, 0xdf, 0xcd, 0x3e, 0x87, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x12, 0x89, 0xe0, 0xe5, 0xe9:
		if !s.stats.InWorld {
			return nil, walk.ErrBad
		}
		return p.Raw, nil
	default:
		return nil, walk.ErrUnknown
	}
}

// ErrIncompatibleTerrain marks a host world the Switch guest cannot use.
// Keep the original error for troubleshooting and capture replay.
var ErrIncompatibleTerrain = errors.New("incompatible Wii U terrain")

func (s *wiiUHostSession) toGuest(p walk.Packet) ([]byte, error) {
	switch p.ID {
	case 2:
		if !s.asked || s.stats.PreLogin || len(p.UIDs) != 1 || binary.BigEndian.Uint16(p.Raw[1:]) != walk.WiiU.NetVersion() {
			return nil, walk.ErrBad
		}
		id := lce.SwitchUID(s.seat.Host)
		i := p.UIDs[0]
		s.world.IDs.Pair(p.Raw[i:i+20], id[:])
	case 1:
		if !s.logged || s.stats.Login {
			return nil, walk.ErrBad
		}
	case 0:
	default:
		if !s.stats.Login {
			return nil, walk.ErrBad
		}
	}
	// A column may carry six-byte updates after its compressed body.
	// Their state layout has not been verified across these editions.
	if p.ID == 0x33 && len(p.Raw) >= 21 {
		end := 19 + int(binary.BigEndian.Uint32(p.Raw[15:])&0x3fffffff)
		if end+2 <= len(p.Raw) && binary.BigEndian.Uint16(p.Raw[end:]) != 0 {
			return nil, fmt.Errorf("%w: trailing column updates", ErrIncompatibleTerrain)
		}
	}
	out, err := s.world.Convert(p)
	if err != nil {
		switch p.ID {
		case 1, 0x33, 0x34, 0x35:
			return nil, fmt.Errorf("%w: %w", ErrIncompatibleTerrain, err)
		}
		return nil, err
	}
	s.stats.Packets++
	switch p.ID {
	case 2:
		// Switch checks the host account as a UTF-16 hexadecimal string.
		// Wii U supplies a display name in the same position.
		out, err = hostPreLogin(out, p.UIDs[0], fmt.Sprintf("%016x", s.seat.Host))
		if err != nil {
			return nil, err
		}
		s.stats.PreLogin = true
	case 1:
		s.stats.Login = true
	case 0xd6:
		s.stats.InWorld = true
	case 0x33:
		s.stats.Chunks++
	}
	return out, nil
}

// One event loop owns both streams, including UID mappings and spawn order.
func (s *wiiUHostSession) run(ctx context.Context, done <-chan struct{}, host <-chan []byte, hold time.Duration) error {
	guestIdle, hostIdle := time.NewTimer(20*time.Second), time.NewTimer(30*time.Second)
	defer guestIdle.Stop()
	defer hostIdle.Stop()
	var deadline <-chan time.Time
	if hold > 0 {
		timer := time.NewTimer(hold)
		defer timer.Stop()
		deadline = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("Wii U station stopped")
		case <-guestIdle.C:
			return errors.New("Switch guest idle")
		case <-hostIdle.C:
			return errors.New("Wii U host idle")
		case <-deadline:
			return nil
		case b, ok := <-s.seat.Incoming:
			if !ok {
				return nil
			}
			if err := s.guest(b); err != nil {
				return err
			}
			if s.left {
				return nil
			}
			guestIdle.Reset(20 * time.Second)
		case b := <-host:
			if err := s.host(b); err != nil {
				return err
			}
			hostIdle.Reset(30 * time.Second)
		}
	}
}
