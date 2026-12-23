package lce

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSwitchPlayerNames(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Linked", "Linked"}, {"12345678901234567", "1234567890123456"}, {"猫🎮", "猫🎮"}, {"12345678901234猫", "12345678901234"}, {"A\x00B", "A"}, {"Z\xff", "Z"}, {"", ""},
	} {
		got := bytes.Repeat([]byte{0xab}, 180)
		want := bytes.Clone(got)
		clear(want[:16])
		clear(want[36:100])
		copy(want, tc.want)
		for i, r := range []rune(tc.want) {
			binary.LittleEndian.PutUint32(want[36+4*i:], uint32(r))
		}
		PutSwitchPlayerName(got[:16], got[36:100], tc.in)
		if !bytes.Equal(got, want) {
			t.Fatalf("wrong fields for %q", tc.in)
		}
		fe := SwitchHello(123, tc.in)
		if len(fe) != 857 || !bytes.Equal(fe[137:153], want[:16]) || !bytes.Equal(fe[281:345], want[36:100]) || !bytes.Equal(fe[153:281], make([]byte, 128)) || binary.LittleEndian.Uint64(fe[25:]) != 123 {
			t.Fatal("FE layout changed")
		}
	}
}
