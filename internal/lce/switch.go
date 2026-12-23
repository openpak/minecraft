package lce

import (
	"encoding/binary"
	"unicode/utf8"

	"github.com/openpak/minecraft/internal/lce/walk"
)

// SwitchUID is the synthetic station identity used for the authenticated
// guest. Use both halves in the greeting and the same bytes at login.
func SwitchUID(pid uint64) [32]byte {
	var id [32]byte
	binary.LittleEndian.PutUint64(id[:], pid)
	binary.LittleEndian.PutUint64(id[16:], pid)
	id[24] = 1 // Online player in the greeting and login packets.
	return id
}

func SwitchHello(pid uint64, name string) []byte {
	b := make([]byte, 857)
	b[0], b[1], b[5] = 0xfe, 1, 1
	uid := SwitchUID(pid)
	copy(b[9:41], uid[:])
	PutSwitchPlayerName(b[137:153], b[281:345], name)
	return b
}

func SwitchLogin(pid uint64, name string) []byte {
	uid := SwitchUID(pid)
	b := append([]byte{1, 0, 0, 1, 60}, utf16be(name)...)
	b = append(b, make([]byte, 25)...)
	b = append(b, uid[:]...)
	b = append(b, uid[:]...)
	return append(b, make([]byte, 46)...)
}

func SwitchPreLogin(name string) []byte {
	b := binary.BigEndian.AppendUint16([]byte{0xe8}, walk.Switch.NetVersion())
	return append(b, utf16be(name)...)
}

// PutSwitchPlayerName fills the narrow and UTF-32LE fields of a Switch
// player. FE groups four narrow names before the wide names. FF places
// the two fields at offsets 40 and 76 in each 224-byte row.
// Keep the two forms aligned, including at the 16-byte nickname limit.
func PutSwitchPlayerName(narrow, wide []byte, name string) {
	clear(narrow)
	clear(wide)
	for len(name) > 0 && len(wide) >= 4 {
		r, n := utf8.DecodeRuneInString(name)
		if r == 0 || r == utf8.RuneError && n == 1 || n > len(narrow) {
			break
		}
		copy(narrow, name[:n])
		binary.LittleEndian.PutUint32(wide, uint32(r))
		narrow, wide, name = narrow[n:], wide[4:], name[n:]
	}
}
