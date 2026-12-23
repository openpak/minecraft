package walk

import "encoding/binary"

// The Switch omits the final Wii U level field on both login and respawn.
// The level type is a length-prefixed UTF-16BE string.
func worldLevel(levelType []byte) uint32 {
	if len(levelType) >= 10 && string(levelType[:10]) == "\x00\x04\x00f\x00l\x00a\x00t" {
		return 4
	}
	return 63
}

func convertRespawn(b []byte, from Dialect, settings [6]byte) ([]byte, error) {
	p, err := Next(b, from)
	if err != nil {
		return nil, err
	}
	if p.ID != 9 || len(p.Raw) != len(b) {
		return nil, ErrBad
	}
	// After the level type, seed and four common bytes, Switch carries
	// the same six settings as login. Preserve the optional position intact.
	n := int16(binary.BigEndian.Uint16(b[3:]))
	if n < 0 {
		return nil, ErrBad
	}
	at := 5 + 2*int(n) + 12
	level := worldLevel(b[3:])
	out := make([]byte, 0, len(b)+2)
	out = append(out, b[:at]...)
	if from == Switch {
		out = append(out, b[at+6:]...)
		return binary.BigEndian.AppendUint32(out, level), nil
	}
	if binary.BigEndian.Uint32(b[len(b)-4:]) != level {
		return nil, ErrBad
	}
	out = append(out, settings[:]...)
	return append(out, b[at:len(b)-4]...), nil
}
