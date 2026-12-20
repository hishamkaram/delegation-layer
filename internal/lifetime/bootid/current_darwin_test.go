//go:build darwin

package bootid

import (
	"strings"
	"testing"
)

func TestDarwinBootIDUsesStableKernelSession(t *testing.T) {
	first, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	second, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "darwin:boot-session:") || Compare(first, second) != Same {
		t.Fatalf("unstable or invalid boot-session identity: %q, %q", first, second)
	}
	if Compare("darwin:1790770768:55074", first) != Unknown {
		t.Fatal("legacy wall-clock timestamp was accepted as boot proof")
	}
}
