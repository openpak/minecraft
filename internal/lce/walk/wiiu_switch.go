package walk

import (
	"encoding/binary"

	"github.com/openpak/minecraft/internal/lcechunk"
)

// WiiUHostToSwitch keeps entity layout and player mappings for one Wii U
// world. Feed parsed packets in order. Unsupported layouts fail closed.
type WiiUHostToSwitch struct {
	Superflat bool
	IDs       UIDMap
	Settings  [6]byte
	animals   entityLayouts
}

// WiiUSurvivalLoginToSwitch expands a parsed Wii U survival login. The caller
// supplies the six Switch world settings absent on Wii U, and a per-session
// UID map seeded with the linked guest identity.
func WiiUSurvivalLoginToSwitch(p Packet, ids *UIDMap, settings [6]byte) ([]byte, error) {
	return wiiULogin(p, ids, settings, 63)
}

func wiiULogin(p Packet, ids *UIDMap, settings [6]byte, level uint32) ([]byte, error) {
	if ids == nil || p.ID != 1 || len(p.UIDs) != 2 || p.UIDs[0] < 1 || p.UIDs[1] != p.UIDs[0]+20 ||
		len(p.Raw)-p.UIDs[1]-20 != 44 || binary.BigEndian.Uint32(p.Raw[len(p.Raw)-4:]) != level {
		return nil, ErrBad
	}
	b := Translate(p, WiiU, Switch, ids)
	if len(b) != len(p.Raw)+24 {
		return nil, ErrBad
	}
	n := len(b) - 44
	out := make([]byte, 0, len(b)+2)
	out = append(out, b[:n+25]...)
	out = append(out, settings[:]...)
	return append(out, b[n+25:n+40]...), nil
}

// Convert handles the replay subset of Wii U host packets.
func (h *WiiUHostToSwitch) Convert(p Packet) ([]byte, error) {
	if len(p.Raw) == 0 || p.Raw[0] != p.ID {
		return nil, ErrBad
	}
	r := rd{b: p.Raw, i: 1, d: WiiU}
	switch p.ID {
	case 1:
		if h.Superflat {
			return wiiULogin(p, &h.IDs, h.Settings, 4)
		}
		return WiiUSurvivalLoginToSwitch(p, &h.IDs, h.Settings)
	case 0x09:
		return convertRespawn(p.Raw, WiiU, h.Settings)
	case 0x03:
		return timeAnnouncement(p.Raw, wiiUTime, switchTime), nil
	case 0x02:
		return Translate(p, WiiU, Switch, &h.IDs), nil
	// Shared host layouts observed in both survival streams. Keep an
	// explicit list so a new packet cannot silently cross dialects.
	case 0x00, 0x04, 0x05, 0x06, 0x08, 0x10, 0x1c, 0x23, 0x2b, 0x2c, 0x46, 0x47, 0x67, 0x68, 0x6a, 0x9b,
		0xa3, 0xa5, 0xa6, 0xc8, 0xc9, 0xca, 0xd6:
		return p.Raw, nil
	// Relative entity deltas and rotations are packed fields in both readers.
	// Only the absolute coordinate packets below change width. Sound events
	// have two variable-length fields before their fixed payload.
	case 0x12, 0x16, 0x1e, 0x1f, 0x20, 0x21, 0x26, 0x32, 0x36, 0x37, 0x3d, 0x3e, 0x3f, 0x84, 0xa4, 0xd5, 0xea:
		return p.Raw, nil
	case 0x34:
		var out []byte
		wiiUChunkBlocks(&r, &out)
		if r.err != nil {
			return nil, r.err
		}
		if r.i != len(p.Raw) {
			return nil, ErrBad
		}
		return out, nil
	case 0x33, 0x35:
		return WiiUTerrainToSwitch(p)
	case 0x14:
		delete(h.animals, r.i32())
		out := Translate(p, WiiU, Switch, &h.IDs)
		return wiiUMetadata(out, p.Metadata+len(out)-len(p.Raw), false)
	case 0x28:
		return wiiUMetadata(p.Raw, p.Metadata, h.animals[r.varint()])
	case 0x1d:
		for n := r.varint(); n > 0 && r.err == nil; n-- {
			delete(h.animals, r.i32())
		}
		return p.Raw, r.err
	case 0x17, 0x18, 0x22:
		animal := h.animals.position(&r, p.ID)
		if r.err != nil || len(p.Raw) < r.i+6 {
			return nil, ErrShort
		}
		out := make([]byte, 0, len(p.Raw)+6)
		out = append(out, p.Raw[:r.i]...)
		for range 3 {
			out = binary.BigEndian.AppendUint32(out, uint32(r.i16()))
		}
		out = append(out, p.Raw[r.i:]...)
		if p.ID == 0x18 {
			return wiiUMetadata(out, p.Metadata+6, animal)
		}
		return out, nil
	default:
		return nil, ErrUnknown
	}
}

// Skip only Wii U-specific entries, preserving sparse updates and any
// compressed NBT following the terminator.
func wiiUMetadata(b []byte, start int, animal bool) ([]byte, error) {
	if start <= 0 || start >= len(b) {
		return nil, ErrBad
	}
	r := rd{b: b, i: start, d: WiiU}
	out := make([]byte, start, len(b))
	copy(out, b[:start])
	for r.err == nil {
		field := r.u8()
		if field == 255 {
			return append(out, b[r.i-1:]...), nil
		}
		at := r.i
		kind := r.u8()
		r.metaValue(kind)
		if r.err != nil {
			return nil, r.err
		}
		if field == 6 || animal && field == 20 {
			if field == 6 && kind != 6 || field == 20 && kind != 1 {
				return nil, ErrBad
			}
			continue
		}
		if animal && field > 20 {
			field--
		}
		if field > 6 {
			field--
		}
		out = append(out, byte(field))
		out = append(out, b[at:r.i]...)
	}
	return nil, r.err
}

// Wii U packs two signed chunk coordinates and a count into the header.
// State and Y are carried within this batch only. Switch batches carry a
// seven-bit count, so start each group with an explicit block ID.
func wiiUChunkBlocks(r *rd, out *[]byte) {
	header := r.u32()
	if r.err != nil {
		return
	}
	x, z := int32(header<<12)>>22, int32(header<<22)>>22
	n := int(header >> 20 & 255)
	if out != nil && (header>>28 != 0 || n == 0) {
		r.err = ErrBad
		return
	}
	var state uint32
	y := 0
	for i := 0; i < n; i++ {
		flags := r.u8()
		switch {
		case flags&0x40 != 0:
			state = uint32(flags & 63)
			for shift := 6; ; shift += 7 {
				v := r.u8()
				if r.err != nil {
					return
				}
				if shift >= 32 || shift == 27 && v > 31 {
					r.err = ErrBad
					return
				}
				state |= uint32(v&127) << shift
				if v&128 == 0 {
					break
				}
			}
		case flags&0x20 != 0:
			state = uint32(flags & 15)
		default:
			state = state&^15 | uint32(flags&15)
		}
		xz := r.u8()
		if flags&0x80 != 0 {
			y = r.u8()
		}
		if r.err != nil {
			return
		}
		if out == nil {
			continue
		}
		if state > 0xfff {
			r.err = lcechunk.ErrSwitchBlockRange
			return
		}
		if i%127 == 0 {
			*out = binary.BigEndian.AppendUint16(append(*out, 0x34), uint16(x))
			*out = binary.BigEndian.AppendUint16(*out, uint16(z))
			*out = append(*out, byte(min(127, n-i)))
		}
		*out = append(*out, byte(xz), 0x80, byte(y), byte(state>>4), byte(state&15))
	}
}
