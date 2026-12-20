package historicalpair

import (
	"os"
	"path/filepath"
	"testing"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
)

// Files is the location of one scenario's finite supervisor and its logs.
type Files struct {
	Directory, Root, Ready, Status, Commands, Starts string
}

func (f Files) Install(t *testing.T, generation, client, daemon string) {
	t.Helper()
	pid := filepath.Join(f.Root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, client, Client(generation, f.Ready, pid, f.Status, f.Commands))
	execfixture.WriteExecutable(t, daemon, Daemon(generation, f.Ready, pid, f.Starts))
}

// Remove retires the two fixture executables in client, daemon order.
func Remove(t *testing.T, client, daemon string) {
	t.Helper()
	for _, path := range []string{client, daemon} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
