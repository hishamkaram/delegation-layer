package testsupport

import (
	"os"
	"path/filepath"
	"testing"
)

// FixtureVersion names the serialized test fixture baseline. Runtime
// admission accepts any nonempty observed version whose behavior matches
// the validated command/schema contract.
const FixtureVersion = "4.0.4"

func FiniteExecutable(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-supervisor")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
