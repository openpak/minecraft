package walk

import (
	"encoding/binary"
	"errors"

	"github.com/openpak/minecraft/internal/lcechunk"
)

// SwitchHost tracks identity and entity layouts for one Switch-hosted world.
// Use one instance per session in host packet order.
type SwitchHost struct {
	IDs     UIDMap
	animals entityLayouts
}

// Convert converts a Switch host packet for a Wii U client. Call
// only on a complete packet parsed as Switch. The reverse login is produced
// by the guest adapter, using the guest's linked Switch identity.
func (h *SwitchHost) Convert(p Packet) ([]byte, error) {
	ids := &h.IDs
	b := p.Raw
	switch p.ID {
	case 0x03:
		return timeAnnouncement(b, switchTime, wiiUTime), nil
	case 0x09:
		return convertRespawn(b, Switch, [6]byte{})
	case 0x14:
		delete(h.animals, int(binary.BigEndian.Uint32(b[1:])))
		out := Translate(p, Switch, WiiU, ids)
		return switchMetadata(out, p.Metadata-(len(b)-len(out)), false)
	case 0x28:
		r := rd{b: b, i: 1}
		id := r.varint()
		return switchMetadata(b, p.Metadata, h.animals[id])
	case 0x1d:
		r := rd{b: b, i: 1}
		for n := r.varint(); n > 0 && r.err == nil; n-- {
			delete(h.animals, r.i32())
		}
		return b, r.err
	case 0x34:
		r := rd{b: b, i: 1, d: Switch}
		var out []byte
		switchChunkBlocks(&r, &out)
		if r.err != nil {
			return nil, r.err
		}
		return out, nil
	case 0x35:
		return switchBlockUpdate(b)
	case 0x33:
		return lcechunk.SwitchToWiiU(b)
	case 0x17, 0x18, 0x22:
		// Entity positions are three ints in Switch and three shorts on Wii U.
		r := rd{b: b, i: 1, d: Switch}
		animal := h.animals.position(&r, p.ID)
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
		out = append(out, b[r.i:]...)
		if p.ID == 0x18 {
			return switchMetadata(out, p.Metadata-6, animal)
		}
		return out, nil
	case 1:
		// The 1.0.17 host has six extra world-size bytes and lacks the
		// final four bytes of the Wii U survival login.
		if len(p.UIDs) != 2 || len(b)-p.UIDs[1]-32 != 46 {
			return nil, ErrBad
		}
		out := Translate(p, Switch, WiiU, ids)
		n := len(out) - 46
		out = append(out[:n+25], out[n+31:]...)
		at := 7 + 2*int(binary.BigEndian.Uint16(b[5:]))
		if at+2 > len(b) {
			return nil, ErrBad
		}
		return binary.BigEndian.AppendUint32(out, worldLevel(b[at:])), nil
	}
	return Translate(p, Switch, WiiU, ids), nil
}

// Wii U has a boolean at index 6 before the Switch string, and a
// second integer at index 20 for the observed land animals. Leave
// Wii U-only fields at their client defaults. Sparse updates must not
// reset them. The 0xff terminator can be followed by compressed NBT.
func switchMetadata(b []byte, start int, animal bool) ([]byte, error) {
	if start <= 0 || start >= len(b) {
		return nil, ErrBad
	}
	r := rd{b: b, i: start}
	out := append([]byte(nil), b...)
	for r.err == nil {
		at := r.i
		field := r.u8()
		if field == 255 {
			return out, nil
		}
		index := field
		if field >= 6 {
			index++
		}
		if animal && field >= 19 {
			index++
		}
		if index >= 255 {
			return nil, ErrBad
		}
		r.metaValue(r.u8())
		if r.err != nil {
			return nil, r.err
		}
		out[at] = byte(index)
	}
	return nil, r.err
}

// Switch sends a standard 26/12/26 BlockPos followed by the primary
// state and a flag byte. Wii U packs X/Y/Z/flags into 10/8/10/4 bits
// and adds a secondary block state. Never wrap out-of-range positions.
func switchBlockUpdate(b []byte) ([]byte, error) {
	pos := binary.BigEndian.Uint64(b[1:])
	x, y, z := int64(pos)>>38, int64(pos>>26&0xfff), int64(pos<<38)>>38
	if x < -512 || x > 511 || z < -512 || z > 511 || y > 255 || b[11] > 15 {
		return nil, errors.New("Switch block update outside Wii U range")
	}
	return appendWiiUChange(nil, int(x), int(y), int(z), b[11], binary.BigEndian.Uint16(b[9:])), nil
}

func appendWiiUChange(dst []byte, x, y, z int, flags byte, state uint16) []byte {
	packed := uint32(x)<<22 | uint32(y)<<14 | uint32(z&1023)<<4 | uint32(flags)
	dst = binary.BigEndian.AppendUint32(append(dst, 0x35), packed)
	return append(binary.BigEndian.AppendUint16(dst, state), 0, 0)
}

// Walk the same boundaries when parsing and converting. Expand a batch
// into ordered Wii U changes without carrying state across batches.
func switchChunkBlocks(r *rd, out *[]byte) {
	x, z, n := r.i16()*16, r.i16()*16, r.u8()
	if r.err != nil {
		return
	}
	if out != nil && (x < -512 || x > 496 || z < -512 || z > 496) {
		r.err = errors.New("Switch chunk update outside Wii U range")
		return
	}
	// Bit 7 omits the per-block data bytes for an all-zero batch.
	id := -1
	for i := 0; i < n&0x7f; i++ {
		xz, flags, y := r.u8(), r.u8(), r.u8()
		if flags&0x80 != 0 {
			id = r.u8()
		}
		data := 0
		if n&0x80 == 0 {
			data = r.u8()
		}
		if r.err != nil {
			return
		}
		if id < 0 || flags&0x7f != 0 || data > 15 {
			r.err = ErrBad
			return
		}
		if out != nil {
			*out = appendWiiUChange(*out, x+(xz>>4), y, z+(xz&15), 0, uint16(id<<4|data))
		}
	}
}

// WiiUTerrainToSwitch converts a complete Wii U host column or single
// block change. Reject secondary layers and extended IDs in either form.
func WiiUTerrainToSwitch(p Packet) ([]byte, error) {
	b := p.Raw
	switch p.ID {
	case 0x33:
		return lcechunk.WiiUToSwitch(b)
	case 0x35:
		if len(b) != 9 || b[0] != p.ID {
			return nil, ErrBad
		}
		if b[5]&0xf0 != 0 || binary.BigEndian.Uint16(b[7:]) != 0 {
			return nil, lcechunk.ErrSwitchBlockRange
		}
		packed := binary.BigEndian.Uint32(b[1:])
		x, y, z := int32(packed)>>22, packed>>14&255, int32(packed<<18)>>22
		pos := uint64(x)<<38 | uint64(y)<<26 | uint64(z)&0x3ffffff
		out := binary.BigEndian.AppendUint64([]byte{0x35}, pos)
		return append(out, b[5], b[6], byte(packed&15)), nil
	default:
		return nil, ErrUnknown
	}
}

// Both editions use the same entity prefix before their different coordinate
// widths. Track the observed land animals until removal or ID reuse.
type entityLayouts map[int]bool

func (animals *entityLayouts) position(r *rd, packet byte) bool {
	if packet == 0x22 {
		r.varint()
		return false
	}
	id := r.u16()
	r.jutf()
	delete(*animals, id)
	if packet == 0x17 {
		r.skip(1)
		return false
	}
	switch r.varint() {
	case 90, 91, 92, 93, 95, 100:
		if *animals == nil {
			*animals = make(entityLayouts)
		}
		(*animals)[id] = true
		return true
	}
	return false
}

const (
	switchTime = 93
	wiiUTime   = 99
)

// timeAnnouncement receives a complete ClientboundChat packet. Set Day and
// Set Night share a template with one VarInt and no other flexible fields.
// Template numbers overlap unrelated messages in the other edition.
func timeAnnouncement(b []byte, from, to uint16) []byte {
	if len(b) < 8 || binary.BigEndian.Uint16(b[1:]) != from || binary.BigEndian.Uint32(b[3:]) != 0x100 {
		return b
	}
	out := append([]byte(nil), b...)
	binary.BigEndian.PutUint16(out[1:], to)
	return out
}
