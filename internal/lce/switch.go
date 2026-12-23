package lce

import (
	"encoding/binary"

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
	copy(b[137:153], name)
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
