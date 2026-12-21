package drainstate

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func UnlinkedMigration(ctx context.Context, pin taskdir.RootPin) (string, error) {
	_, upgrade, err := upgradeview.Observe(ctx, pin, "")
	if err != nil || upgrade {
		return "", err
	}
	phase, found, err := generationhistory.ObservePrivateMigrationPhase(pin.Root())
	if err != nil || !found {
		return "", err
	}
	switch phase {
	case generationhistory.PrivateMigrationAccepted:
		return "ordinary_migration_accepted_pending", nil
	case generationhistory.PrivateMigrationPredecessorShutdownRequested:
		return "ordinary_migration_predecessor_shutdown_requested_pending", nil
	case generationhistory.PrivateMigrationPredecessorShutdownDispatched:
		return "ordinary_migration_predecessor_shutdown_dispatched_pending", nil
	case generationhistory.PrivateMigrationPredecessorStopped:
		return "ordinary_migration_predecessor_stopped_pending", nil
	default:
		return "", queueprotocol.ErrBinding
	}
}
