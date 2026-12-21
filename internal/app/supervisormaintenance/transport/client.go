package transport

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func OpenClient(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options pueue.Options) (*pueue.Client, error) {
	observed, found, err := upgradejournal.Active(ctx, store)
	if err != nil {
		return nil, err
	}
	if found {
		return pueue.ProbeSavedPrivateUpgradeControl(ctx, store.Root, observed.Predecessor, options, func(context.Context) (string, string, error) {
			return clientExecutable, daemonExecutable, nil
		})
	}
	client, err := pueue.BindSavedForMigrationWithClient(ctx, binding, clientExecutable, options)
	// Only the optional upgrade probe can report clean transport absence.
	if client == nil && err == nil {
		return nil, task.ErrEvidenceFault
	}
	return client, err
}
