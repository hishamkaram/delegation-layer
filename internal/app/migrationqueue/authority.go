package migrationqueue

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Authorize is the application-owned migration policy.
// Pueue supplies the snapshot and performs only the already-authorized queue
// transition; all Delegate labels and terminal evidence stay here.
func Authorize(ctx context.Context, stateRoot string, legacy supervisorref.SupervisorRef, jobs []queuestatus.Job) (resultErr error) {
	if ctx == nil {
		return context.Canceled
	}
	var store *taskdir.Store
	if err := OpenStore(ctx, stateRoot, &store); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	return Assess(ctx, store, legacy, jobs)
}

// Assess classifies the transition assessment of the
// legacy queue. A failure to prove a record durable means no migration
// state, so a retry repeats the proof instead of migrating the supervisor.
func Assess(ctx context.Context, store *taskdir.Store, legacy supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	_, err := queuecleanup.New().AssessMaintenanceForTransition(ctx, store, legacy, jobs)
	if err != nil && !supervisormaintenance.MaintenanceBusy(err) {
		return prooferr.Classify(queueprotocol.ErrPrivateSupervisorMigrationRequired, err)
	}
	return err
}

func OpenStore(ctx context.Context, stateRoot string, store **taskdir.Store) error {
	if *store != nil {
		return nil
	}
	var err error
	*store, err = taskdir.OpenStoreWithPredicatesContext(ctx, stateRoot, predicate.Default())
	if err != nil {
		return prooferr.Classify(queueprotocol.ErrPrivateSupervisorMigrationRequired, fmt.Errorf("inspect ended Delegate task state: %w", err))
	}
	return nil
}
