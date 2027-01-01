// Package commandhold keeps a fixture command running until its test has seen
// that it still runs. A fixed sleep ends by itself while a busy host delays the
// test.
package commandhold

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

const name = "hold"

// Shell waits in a fixture script, whose FAKE_LOG names its log file, while the
// test holds the command.
const Shell = `while [ -e "$(dirname "$FAKE_LOG")/` + name + `" ]; do sleep 0.05; done`

// Hold keeps the next commands that run Shell from ending until release. The
// test releases them before it waits for their end.
func Hold(t *testing.T, logPath string) (release func()) {
	t.Helper()
	path := filepath.Join(filepath.Dir(logPath), name)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	return release
}
