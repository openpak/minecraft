package lce

import (
	"encoding/binary"
	"os"
	"path/filepath"
)

// WriteSyntheticTemplates writes minimal clean-room protocol-conformant template files
// for offline unit and integration tests when MINECRAFT_LCE_TMPL_DIR is pointed at dir.
func WriteSyntheticTemplates(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	helloFE := make([]byte, 257)
	helloFE[0] = 0xFE

	helloFF := make([]byte, 641)
	helloFF[0] = 0xFF

	prelogin := make([]byte, 75)
	prelogin[0] = 0x02
	binary.BigEndian.PutUint16(prelogin[1:], NetVersion)
	binary.BigEndian.PutUint16(prelogin[3:], 8)
	prelogin[26] = 1

	name := utf16be("default")
	login := make([]byte, 0, 130)
	login = append(login, 0x01)
	login = binary.BigEndian.AppendUint32(login, 237)
	login = append(login, name...)
	login = append(login, make([]byte, 109)...)

	loginClient := make([]byte, 109)
	copy(loginClient[2+8+12+3+20-8:], []byte{1})

	// world_sync: valid channel-1 packet stream placing 0xD6 PlayerPosition doubles at spawnOffset (18352):
	// 1079 * 17-byte 0x04 SetTime (18343) + 2 * 4-byte 0x16 TakeItemEntity (8) = 18351 bytes before 0xD6.
	ws := make([]byte, 0, spawnOffset+26)
	for i := 0; i < 1079; i++ {
		ws = append(ws, make([]byte, 17)...)
		ws[i*17] = 0x04
	}
	ws = append(ws, 0x16, 0, 0, 0, 0x16, 0, 0, 0)
	ws = append(ws, 0xD6)
	ws = append(ws, make([]byte, 26)...) // 24B doubles + u8 hasLook=0 + varint teleportID=0

	for fname, data := range map[string][]byte{
		"hello_fe.bin":     helloFE,
		"hello_ff.bin":     helloFF,
		"prelogin.bin":     prelogin,
		"login.bin":        login,
		"login_client.bin": loginClient,
		"world_sync.bin":   ws,
	} {
		if err := os.WriteFile(filepath.Join(dir, fname), data, 0o600); err != nil {
			return err
		}
	}
	return nil
}
