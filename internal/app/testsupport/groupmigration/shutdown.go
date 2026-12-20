package groupmigration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationguard"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// ShutdownFault injects a failure only after the original generation guard
// has committed a durable stopped predecessor, and proves that exact phase.
type ShutdownFault struct{ denied error }

func StopAfterCommit(owner *componentfixture.Owner, setup pueue.Options) (ShutdownFault, pueue.Options) {
	denied := errors.New("injected fault after durable predecessor stop")
	options := owner.SetupOptions(setup)
	options.PrivateGenerationGuard = generationguard.Commit(func(ctx context.Context, root string, commit func() error) error {
		if err := owner.GuardPrivateGenerationCommit(ctx, root, commit); err != nil {
			return err
		}
		var phase generationrecord.MigrationRecord
		data, err := os.ReadFile(filepath.Join(root, ".supervisor", "migration.json"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &phase); err != nil {
			return err
		}
		if phase.LegacyStopped {
			return denied
		}
		return nil
	})

	return ShutdownFault{denied: denied}, options
}

func (f ShutdownFault) RequireStopped(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, successor supervisorref.SupervisorRef, err error) {
	t.Helper()
	if !errors.Is(err, f.denied) {
		t.Fatalf("migration did not stop at the committed shutdown boundary: %v", err)
	}
	var phase generationrecord.MigrationRecord
	historicalstate.Read(t, filepath.Join(owner.Root(), ".supervisor", "migration.json"), &phase)
	waits := owner.DaemonWaits()
	if len(waits) != 1 || phase.LegacyPID != waits[0].PID() || phase.LegacyProcessStart == "" || !phase.LegacyShutdownRequested || !phase.LegacyShutdownDispatched || !phase.LegacyShutdownAcknowledged || !phase.LegacyStopped {
		t.Fatalf("migration lacks actual predecessor shutdown provenance: %+v", phase)
	}
	historicalstate.RequireDaemonIdentity(t, "pinned successor", phase.Successor, successor)
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), setup)
	defer cancel()
	if err = componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
}
