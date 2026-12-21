package supervisorfixture

import (
	"path/filepath"
	"testing"
)

func InstalledCallback(t *testing.T, stateRoot string) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(stateRoot), "delegate-run-terminal-fixture")
	WriteExecutable(t, path, "#!/bin/sh\nprintf 'unexpected component callback execution\\n' >&2\nexit 97\n")
	return path
}
