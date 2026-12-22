package work

import (
	"context"
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/binding/recovery"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Runtime struct {
	Options  pueue.Options
	Lookup   installation.ExecutableLookup
	Registry predicate.Registry
}

func (r Runtime) Inspect(ctx context.Context, root string) (inventory Inventory, resultErr error) {
	store, fresh, err := upgradejournal.OpenStore(ctx, root, r.Registry, true)
	if err != nil {
		return Inventory{}, err
	}
	inventory = Inventory{Running: []string{}, Queued: []string{}}
	if fresh {
		return inventory, nil
	}
	defer func() {
		resultErr = errors.Join(resultErr, store.Close())
		if resultErr != nil {
			inventory = Inventory{}
		}
	}()
	err = pueue.WithExistingBootstrapLockContext(ctx, root, func(locked context.Context) error {
		queue, snapshotErr := r.snapshot(locked, store)
		if snapshotErr != nil {
			return snapshotErr
		}
		for _, candidate := range queue.active {
			active, readErr := queue.inspect(locked, store, candidate)
			if readErr != nil {
				return readErr
			}
			if !active {
				continue
			}
			if candidate.job.State == protocol.StateRunning {
				inventory.Running = append(inventory.Running, candidate.id)
			} else {
				inventory.Queued = append(inventory.Queued, candidate.id)
			}
		}
		return locked.Err()
	})
	slices.Sort(inventory.Running)
	slices.Sort(inventory.Queued)
	return inventory, err
}

type snapshot struct {
	binding supervisorref.SupervisorRef
	active  []row
}

func (r Runtime) selector(root string, saved supervisorref.SupervisorRef) pueue.CompatiblePairSelector {
	return func(ctx context.Context) (string, string, error) {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		return recovery.ResolveRecoveryPrivateSupervisorExecutables(root, saved, r.Lookup)
	}
}

// The caller holds bootstrap EX through snapshot and task attribution. No
// queue command is used to start, repair or recover a supervisor during ask.
func (r Runtime) snapshot(ctx context.Context, store *taskdir.Store) (_ snapshot, resultErr error) {
	binding, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found {
		return snapshot{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	client, err := pueue.ProbeSavedPrivateMaintenanceWithLock(ctx, store.Root, binding, r.Options, r.selector(store.Root, binding))
	if client != nil {
		defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	}
	if err != nil {
		return snapshot{}, err
	}
	if client == nil {
		return snapshot{}, protocol.ErrUnknown
	}
	queue, err := client.Snapshot(ctx)
	if err != nil {
		return snapshot{}, err
	}
	rows, err := activeRows(store.RootID, queue.Jobs)
	return snapshot{binding: binding, active: rows}, err
}

func (s snapshot) inspect(ctx context.Context, store *taskdir.Store, candidate row) (_ bool, resultErr error) {
	td, err := store.OpenTask(candidate.id)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	// A terminal result or seal removes this task from the cancellation
	// candidates. Prove that evidence even during an inventory preview.
	inspection, err := td.InspectDurableContext(ctx)
	if err != nil || inspection.Terminal() || inspection.SealExists {
		return false, err
	}
	if _, err = s.match(ctx, store.Root, td, candidate.job, false); err != nil {
		return false, err
	}
	return true, nil
}

// An omitted receipt is possible only in the add-then-record interruption
// window. The row must still be stashed. An active queued or running row
// without a durable numeric identity never supplies a recovery candidate.
func (s snapshot) match(ctx context.Context, root string, td *taskdir.TaskDir, job status.Job, acting bool) (queueobservation.Observation, error) {
	submit, err := td.ReadSubmission()
	if err != nil {
		return queueobservation.Observation{}, err
	}
	check := pueue.PrivateSupervisorMaintenanceGenerationMatchesWithLock
	if acting {
		check = pueue.ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock
	}
	if ok, matchErr := check(ctx, root, submit.Supervisor, s.binding); matchErr != nil || !ok {
		return queueobservation.Observation{}, prooferr.Classify(protocol.ErrBinding, matchErr)
	}
	identity := protocol.Identity{RootID: submit.RootID, TaskID: submit.TaskID, SpecSHA256: submit.SpecSHA256, MetaSHA256: submit.MetaSHA256}
	read := td.ReadSupervisorReceipt
	if acting {
		read = td.ReadDurableSupervisorReceipt
	}
	receipt, err := read()
	if err == nil {
		identity.NumericTaskID = &receipt.NumericTaskID
	} else if !task.RecordAbsent(err) || job.State != protocol.StateStashed {
		return queueobservation.Observation{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return queueobservation.Match([]status.Job{job}, identity, submit.Supervisor)
}
