package supervisorfixture

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
)

func RemovePID(t *testing.T, stateRoot string) {
	t.Helper()
	path := filepath.Join(stateRoot, privatepath.SupervisorDirectory, "run", "pueue.pid")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func RemoveDaemonState(t *testing.T, stateRoot string) {
	t.Helper()
	readyPath := filepath.Join(stateRoot, privatepath.SupervisorDirectory, "ready")
	if err := os.Remove(readyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Errorf("remove private fixture readiness marker: %v", err)
	}
	RemovePID(t, stateRoot)
}

func AssertStarts(t *testing.T, stateRoot string, want int) {
	t.Helper()
	log := fixturefiles.Read(t, filepath.Join(stateRoot, privatepath.SupervisorDirectory, "daemon-started"))
	if got := strings.Count(string(log), "started\n"); got != want {
		t.Fatalf("private daemon start count=%d, want %d: %q", got, want, log)
	}
}
