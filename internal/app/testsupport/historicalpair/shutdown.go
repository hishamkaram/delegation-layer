package historicalpair

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
)

func (files Files) Stop(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, client *pueue.Client) {
	t.Helper()
	waits := owner.DaemonWaits()
	if len(waits) != 1 {
		t.Fatalf("historical predecessor Wait count = %d, want one actual Start", len(waits))
	}
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), setup)
	defer cancel()
	err := pueue.WithBootstrapLockContext(ctx, files.Root, func(locked context.Context) error {
		if shutdownErr := client.Shutdown(locked); shutdownErr != nil {
			return shutdownErr
		}
		return client.WaitUnavailable(locked)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
}

// StopWithRestore saves the daemon restore state before shutdown, then
// proves the original generation no longer answers a status probe.
func (files Files) StopWithRestore(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, client *pueue.Client) {
	t.Helper()
	restore := filepath.Join(files.Root, ".supervisor", "data", "state.json")
	if err := os.MkdirAll(filepath.Dir(restore), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restore, testfile.Read(t, files.Status), 0o600); err != nil {
		t.Fatal(err)
	}
	files.Stop(t, owner, setup, client)
	if _, err := client.Snapshot(t.Context()); err == nil {
		t.Fatal("stopped predecessor fixture still answers status; cold migration is not established")
	}
}
