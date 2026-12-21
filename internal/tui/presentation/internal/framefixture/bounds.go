package framefixture

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func AssertFits(t *testing.T, text string, width, height int) {
	t.Helper()
	lines := strings.Split(text, "\n")
	if len(lines) > height {
		t.Fatalf("render has %d lines, height %d: %q", len(lines), height, text)
	}
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("render line width %d exceeds %d: %q", got, width, line)
		}
	}
}
