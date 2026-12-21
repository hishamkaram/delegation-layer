package commandline

import (
	"os/exec"
	"testing"
)

func TestEscapePueueArgumentRoundTripsShellValues(t *testing.T) {
	for _, value := range []string{"delegate-run", "path with spaces", "quote'and!bang", "café", "line\nbreak", ""} {
		t.Run(value, func(t *testing.T) {
			command := "printf '%s' " + Escape(value)
			output, err := exec.Command("/bin/sh", "-c", command).Output()
			if err != nil {
				t.Fatal(err)
			}
			if string(output) != value {
				t.Fatalf("escaped value round trip = %q, want %q", output, value)
			}
		})
	}
}
