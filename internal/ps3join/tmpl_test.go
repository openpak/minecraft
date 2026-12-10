package ps3join

import (
	"os"
	"testing"

	"github.com/openpak/minecraft/internal/lce"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lce-tmpl-ps3join-*")
	if err != nil {
		panic(err)
	}
	if err := lce.WriteSyntheticTemplates(dir); err != nil {
		panic(err)
	}
	_ = os.Setenv("MINECRAFT_LCE_TMPL_DIR", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
