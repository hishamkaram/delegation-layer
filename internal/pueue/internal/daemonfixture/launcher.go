package daemonfixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
)

func WithMode(environment []string, key, value string) []string {
	prefix := key + "="
	result := make([]string, 0, len(environment)+1)
	for _, item := range environment {
		if !strings.HasPrefix(item, prefix) {
			result = append(result, item)
		}
	}
	return append(result, prefix+value)
}

func executable(t *testing.T, directory, name, source string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	supervisorfixture.WriteExecutable(t, path, source)
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func Config(t *testing.T, directory string) string {
	t.Helper()
	path := filepath.Join(directory, "pueue.yml")
	if err := os.WriteFile(path, []byte("private fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func DescriptorProbe(t *testing.T, base string) string {
	t.Helper()
	return executable(t, base, "pueued-limit", `#!/bin/sh
set -eu
ulimit -n >"$PUEUE_PRIVATE_DAEMON_MARKER"
`)
}

func SessionProbe(t *testing.T, base string) string {
	t.Helper()
	return executable(t, base, "pueued-session", `#!/bin/sh
set -eu
trap 'exit 99' HUP INT TERM
# The launcher treats the marker's existence as readiness.
printf '%s\n' "$$" >"$PUEUE_PRIVATE_DAEMON_MARKER.pending"
mv "$PUEUE_PRIVATE_DAEMON_MARKER.pending" "$PUEUE_PRIVATE_DAEMON_MARKER"
while [ ! -f "$PUEUE_PRIVATE_DAEMON_RELEASE" ]; do sleep 0.01; done
printf 'survived\n' >"$PUEUE_PRIVATE_DAEMON_SURVIVED"
`)
}
