package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionpage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// BorrowNativeReadContext retains the root identity without inventing a project
// or Gateway origin. The returned guard authorizes observation only.
func (r *ReadOnlyStore) BorrowNativeReadContext(ctx context.Context, expected string) (*ConnectorControlGuard, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := taskdigest.ValidateSHA256(expected); err != nil {
		return nil, err
	}
	guard := &ConnectorControlGuard{store: r.store, rootToken: expected}
	if err := guard.Validate(ctx); err != nil {
		return nil, err
	}
	return guard, nil
}

func (r *ReadOnlyStore) ReadTaskReadRecords(ctx context.Context, id string) (records taskfacts.TaskReadRecords, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		records.StateRoot = r.store.Root
		var err error
		records.Request, records.Meta, records.SpecSHA256, records.MetaSHA256, err = td.loadAndValidatePreparedSetContext(ctx)
		return err
	})
	return records, resultErr
}

func (r *ReadOnlyStore) ReadTaskOutputActivity(ctx context.Context, id string) (activity *outputactivity.OutputActivity, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		var err error
		activity, err = td.ReadOutputActivityContext(ctx)
		return err
	})
	return activity, resultErr
}

func (r *ReadOnlyStore) ReadTaskInteractionState(ctx context.Context, id string) (state *taskinteraction.InteractionState, resultErr error) {
	resultErr = r.readInteractiveTask(ctx, id, func(td *TaskDir) error {
		_, observed, err := td.observedInteraction(ctx)
		if err == nil {
			state = &observed
		}
		return err
	})
	return state, resultErr
}

// readInteractiveTask skips a task that cannot ask questions. Its handle can
// probe the run lease, which decides whether a question can still be answered.
func (r *ReadOnlyStore) readInteractiveTask(ctx context.Context, id string, read func(*TaskDir) error) error {
	return r.probeTaskLocks(ctx, id, func(td *TaskDir) error {
		req, _, _, _, err := td.loadAndValidatePreparedSetContext(ctx)
		if err != nil || !req.RequestedConfig.Interactive {
			return err
		}
		return read(td)
	})
}

// ReadTaskContinuationSession reuses the provider identity validator. Genuine
// absence is separate from corrupt or inaccessible session evidence.
func (r *ReadOnlyStore) ReadTaskContinuationSession(ctx context.Context, id string) (identity *providerref.ProviderRefRecord, absent bool, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		var err error
		identity, absent, err = td.ReadProviderIdentityPresence()
		if absent {
			return nil
		}
		return err
	})
	return identity, absent, resultErr
}

// ReadTaskRunnerReleased borrows only existing run/maintenance locks. A missing
// or held lock is not permission to create, recover or launch anything.
func (r *ReadOnlyStore) ReadTaskRunnerReleased(ctx context.Context, id string) (released bool, resultErr error) {
	resultErr = r.probeTaskLocks(ctx, id, func(td *TaskDir) error {
		var err error
		released, err = td.RunnerLeaseReleased()
		return err
	})
	return released, resultErr
}

// probeTaskLocks lends a handle with the task's existing locks to one read. A
// task that was retired meanwhile is reported as such.
func (r *ReadOnlyStore) probeTaskLocks(ctx context.Context, id string, probe func(*TaskDir) error) (resultErr error) {
	if ctx == nil {
		return context.Canceled
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	defer r.classifyTaskRead(ctx, id, &resultErr)
	return r.withBorrowedConnectorStoreContext(ctx, func(store *Store) (operationErr error) {
		td, err := store.newTaskHandle(id, false)
		if err != nil {
			return err
		}
		defer func() { operationErr = errors.Join(operationErr, td.Close()) }()
		return probe(td)
	})
}

// ReadLaunchedTaskRunnerReleased reports that a launched task lost its runner.
// It leaves the run lock alone until the launch guard exists, because the
// probe would otherwise compete with a runner that is just starting.
func (r *ReadOnlyStore) ReadLaunchedTaskRunnerReleased(ctx context.Context, id string) (released bool, resultErr error) {
	var launched bool
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		var err error
		launched, err = td.store.entryExists(filepath.Join(td.Dir, "provider.start"))
		return err
	})
	if resultErr != nil || !launched {
		return false, resultErr
	}
	return r.ReadTaskRunnerReleased(ctx, id)
}

func (r *ReadOnlyStore) ReadTaskManagedRunnerMigration(ctx context.Context, id string) (migrated bool, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		var err error
		migrated, err = td.HasManagedRunnerMigrationContext(ctx)
		return err
	})
	return migrated, resultErr
}

// readTaskView grants no locks or mutation handle outside taskdir. Its rooted
// read validates physical root identity around the operation.
func (r *ReadOnlyStore) readTaskView(ctx context.Context, id string, read func(*TaskDir) error) (resultErr error) {
	if ctx == nil {
		return context.Canceled
	}
	defer r.classifyTaskRead(ctx, id, &resultErr)
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	pin, err := r.store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	err = func() error {
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		if readErr := r.checkReadContext(ctx); readErr != nil {
			return readErr
		}
		td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
		return read(td)
	}()
	if err != nil {
		return err
	}
	after, err := r.store.PinRootContext(ctx)
	if err == nil && !after.Equal(pin) {
		err = taskfault.ErrIdentityMismatch
	}
	return errors.Join(err, ctx.Err())
}

// ReadTaskRequest passively reads one immutable request without opening task
// locks, initialization, probing, recovery or execution authority.
func (r *ReadOnlyStore) ReadTaskRequest(ctx context.Context, id string) (*taskspec.TaskRecord, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	return td.RecordedRequest()
}

// ReadTaskInteraction reads existing interaction evidence without task locks.
// Its state is ended only when saved records prove it; it never consults leases.
// A journal of the previous release is shown as it was recorded, as before.
func (r *ReadOnlyStore) ReadTaskInteraction(ctx context.Context, id string, after uint64) (_ taskinteraction.InteractionState, _ []taskinteraction.InteractionEvent, _ uint64, resultErr error) {
	defer r.classifyTaskRead(ctx, id, &resultErr)
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return taskinteraction.InteractionState{}, nil, after, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return taskinteraction.InteractionState{}, nil, after, err
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	records, state, err := td.interactionRecords()
	if err != nil {
		return state.InteractionState, nil, after, err
	}
	if !state.Closed && state.Capabilities.AcceptsVersion2() {
		ended, endErr := td.interactionEndRecorded()
		if endErr != nil {
			return state.InteractionState, nil, after, endErr
		}
		if ended {
			state.InteractionState = endedByRecords(state.InteractionState)
		}
	}
	events, cursor, err := interactionpage.Events(records, state.InteractionState, after)
	return state.InteractionState, events, cursor, err
}
