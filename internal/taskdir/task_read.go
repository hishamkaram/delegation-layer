package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// TaskReadRecords contains validated immutable records for Native readers. Meta
// is internal execution data, never a public response or a second state owner.
type TaskReadRecords struct {
	StateRoot  string
	Request    *task.TaskRecord
	Meta       *task.MetaRecord
	SpecSHA256 string
	MetaSHA256 string
}

// BorrowNativeReadContext retains the root identity without inventing a project
// or Gateway origin. The returned guard authorizes observation only.
func (r *ReadOnlyStore) BorrowNativeReadContext(ctx context.Context, expected string) (*ConnectorControlGuard, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := task.ValidateSHA256(expected); err != nil {
		return nil, err
	}
	guard := &ConnectorControlGuard{store: r.store, rootToken: expected}
	if err := guard.Validate(ctx); err != nil {
		return nil, err
	}
	return guard, nil
}

func (r *ReadOnlyStore) ReadTaskReadRecords(ctx context.Context, id string) (records TaskReadRecords, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		records.StateRoot = r.store.Root
		var err error
		records.Request, records.Meta, records.SpecSHA256, records.MetaSHA256, err = td.loadAndValidatePreparedSetContext(ctx)
		return err
	})
	return records, resultErr
}

func (r *ReadOnlyStore) ReadTaskOutputActivity(ctx context.Context, id string) (activity *OutputActivity, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		var err error
		activity, err = td.ReadOutputActivityContext(ctx)
		return err
	})
	return activity, resultErr
}

func (r *ReadOnlyStore) ReadTaskInteractionState(ctx context.Context, id string) (state *task.InteractionState, resultErr error) {
	if err := task.ValidateTaskID(id); err != nil {
		return nil, err
	}
	defer r.classifyTaskRead(ctx, id, &resultErr)
	resultErr = r.withBorrowedConnectorStoreContext(ctx, func(store *Store) (operationErr error) {
		td, err := store.newTaskHandle(id, false)
		if err != nil {
			return err
		}
		defer func() { operationErr = errors.Join(operationErr, td.Close()) }()
		req, _, _, _, err := td.loadAndValidatePreparedSetContext(ctx)
		if err != nil || !req.RequestedConfig.Interactive {
			return err
		}
		observed, err := td.InteractionState()
		if err == nil {
			state = &observed
		}
		return err
	})
	return state, resultErr
}

// ReadTaskContinuationSession reuses the provider identity validator. Genuine
// absence is separate from corrupt or inaccessible session evidence.
func (r *ReadOnlyStore) ReadTaskContinuationSession(ctx context.Context, id string) (identity *task.ProviderRefRecord, absent bool, resultErr error) {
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
	if err := task.ValidateTaskID(id); err != nil {
		return false, err
	}
	resultErr = r.withBorrowedConnectorStoreContext(ctx, func(store *Store) (operationErr error) {
		td, err := store.newTaskHandle(id, false)
		if err != nil {
			return err
		}
		defer func() { operationErr = errors.Join(operationErr, td.Close()) }()
		released, operationErr = td.RunnerLeaseReleased()
		return operationErr
	})
	return released, resultErr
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
	if err := task.ValidateTaskID(id); err != nil {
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
		err = task.ErrIdentityMismatch
	}
	return errors.Join(err, ctx.Err())
}
