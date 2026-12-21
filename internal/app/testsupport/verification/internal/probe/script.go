package probe

import (
	"os"
	"testing"
)

const Name = "verification-probe"

// Write reports which executable ran and the child's
// environment; it uses only shell builtins so an empty PATH still runs it.
func Write(t *testing.T, path, label string) {
	t.Helper()
	script := "#!/bin/sh\nprintf '%s marker=%s ambient=%s pwd=%s' '" + label + "' \"${VERIFICATION_MARKER-unset}\" \"${VERIFICATION_AMBIENT_ONLY-unset}\" \"$PWD\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}
