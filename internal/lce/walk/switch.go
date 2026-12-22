package walk

import (
	"encoding/binary"
	"errors"

	"github.com/openpak/minecraft/internal/lcechunk"
)

// SwitchHostPacket converts a Switch host packet for a Wii U client. Call
// only on a complete packet parsed as Switch. The reverse login is produced
// by the guest adapter, using the guest's linked Switch identity.
func SwitchHostPacket(p Packet, ids *UIDMap) ([]byte, error) {
	b := p.Raw
	switch p.ID {
	case 0x33:
		return lcechunk.SwitchToWiiU(b)
	case 0x17, 0x18, 0x22:
		// Entity positions are three ints in Switch and three shorts on Wii U.
		r := rd{b: b, i: 3, d: Switch}
		if p.ID == 0x22 {
			r.i = 1
		} else {
			r.jutf()
		}
		if p.ID == 0x17 {
			r.skip(1)
		} else {
			r.varint()
		}
		if r.err != nil || len(b) < r.i+12 {
			return nil, ErrShort
		}
		out := append([]byte(nil), b[:r.i]...)
		for k := 0; k < 3; k++ {
			v := r.i32()
			if v < -32768 || v > 32767 {
				return nil, errors.New("Switch entity position outside Wii U range")
			}
			out = binary.BigEndian.AppendUint16(out, uint16(v))
		}
		return append(out, b[r.i:]...), nil
	case 1:
		// The 1.0.17 host has six extra world-size bytes and lacks the
		// final four bytes of the Wii U survival login.
		if len(p.UIDs) != 2 || len(b)-p.UIDs[1]-32 != 46 {
			return nil, ErrBad
		}
		out := Translate(p, Switch, WiiU, ids)
		n := len(out) - 46
		out = append(out[:n+24], out[n+30:]...)
		return append(out, 0, 0, 0, 63), nil
	}
	return Translate(p, Switch, WiiU, ids), nil
}
