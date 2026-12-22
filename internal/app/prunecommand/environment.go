package prunecommand

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"

	"github.com/hishamkaram/delegation-layer/internal/app/prunefacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Environment is the command's clock and supervisor queue edge.
type Environment struct {
	now func() time.Time
	// bootstrap owns exactly one snapshot or mutation batch.
	bootstrap func(context.Context, string, func(context.Context) error) error
	// observeQueue runs under the root bootstrap lease and returns one
	// complete queue snapshot, or an unobserved queue.
	observeQueue func(context.Context, *taskdir.Store) (prunefacts.Queue, error)
	// transitionPending reads the persisted supervisor transition records.
	// It runs under the root bootstrap lease, which their writers hold.
	transitionPending func(*taskdir.Store) (bool, error)
	// batchTasks and batchDuration bound one bootstrap-lease batch.
	batchTasks    int
	batchDuration time.Duration
}

func New(options func() pueue.Options, lookup func() installation.ExecutableLookup) Environment {
	return Environment{now: time.Now, bootstrap: pueue.WithExistingBootstrapLockContext, observeQueue: func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		return observePrivatePruneQueue(locked, store, options, lookup)
	}, transitionPending: privatePruneTransitionPending, batchTasks: pruneBatchTasks, batchDuration: pruneBatchDuration}
}

func privatePruneTransitionPending(store *taskdir.Store) (bool, error) {
	return pueue.PrivateRuntimeTransitionPending(store.Root)
}

// observePrivatePruneQueue probes the root's published private supervisor
// without starting or recovering it. Anything short of a complete snapshot is
// an unobserved queue; only an interruption is returned.
func observePrivatePruneQueue(locked context.Context, store *taskdir.Store, options func() pueue.Options, lookup func() installation.ExecutableLookup) (queue prunefacts.Queue, resultErr error) {
	binding, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found {
		return prunefacts.Queue{}, nil
	}
	client, err := pueue.ProbeSavedPrivateMaintenanceWithLock(locked, store.Root, binding, options(), func(context.Context) (string, string, error) {
		return migrationtarget.Pair(lookup())
	})
	if err != nil || client == nil {
		return prunefacts.Queue{}, pruneInterruption(locked, err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, pruneInterruption(locked, client.CloseAfterPending(resultErr)))
	}()
	snapshot, err := client.Snapshot(locked)
	if err != nil {
		return prunefacts.Queue{}, pruneInterruption(locked, err)
	}
	return prunefacts.QueueFromJobs(store.RootID, snapshot.Jobs), nil
}

func pruneInterruption(ctx context.Context, err error) error {
	if err != nil && prunefacts.Interrupted(ctx, err) {
		return err
	}
	return nil
}
