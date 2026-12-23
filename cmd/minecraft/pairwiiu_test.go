package main

import (
	"strings"
	"testing"
)

func TestPairWiiURejectsInvalidConfiguration(t *testing.T) {
	t.Setenv("MINECRAFT_TEST_HOST", "host")
	t.Setenv("MINECRAFT_TEST_GUEST", "host")
	for _, args := range [][]string{nil, {"-gathering", "0"}, {"-gathering", "4294967296"}, {"-gathering", "3", "extra"}} {
		if err := pairWiiU(args); err == nil || !strings.Contains(err.Error(), "gathering") {
			t.Fatalf("accepted invalid gathering %v: %v", args, err)
		}
	}
	args := []string{"-gathering", "3"}
	if err := pairWiiU(args); err == nil || !strings.Contains(err.Error(), "distinct") {
		t.Fatal("same account", err)
	}
	t.Setenv("MINECRAFT_TEST_GUEST", "guest")
	t.Setenv("MINECRAFT_NEX_URL", "")
	if err := pairWiiU(args); err == nil || !strings.Contains(err.Error(), "MINECRAFT_NEX_URL") {
		t.Fatal("missing service", err)
	}
}
