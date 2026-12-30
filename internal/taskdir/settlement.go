package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// RemoteTaskClosed validates terminal and canonical closure facts without
// acquiring recovery authority or starting commands.
func (r *ReadOnlyStore) RemoteTaskClosed(ctx context.Context, id string) (bool, error) {
	return r.remoteTaskClosed(ctx, id, (*TaskDir).InspectContext, func(ctx context.Context, td *TaskDir) (lifetimeclosure.LifetimeEvidence, error) {
		return lifetimeread.LoadEvidence(ctx, td)
	})
}

// ProveRemoteTaskClosed is RemoteTaskClosed for byte retirement, which
// deletes the task's remote bytes on the answer: the terminal record and the
// closure are proven durable first. A task that is not closed costs no
// lifetime barrier.
func (r *ReadOnlyStore) ProveRemoteTaskClosed(ctx context.Context, id string) (bool, error) {
	return r.remoteTaskClosed(ctx, id, (*TaskDir).InspectDurableContext, func(ctx context.Context, td *TaskDir) (lifetimeclosure.LifetimeEvidence, error) {
		proof, err := td.LoadDurableLifetimeEvidenceContext(ctx, lifetimeread.AcceptClosed)
		if err != nil {
			return lifetimeclosure.LifetimeEvidence{}, err
		}
		return proof.Require()
	})
}

// ProveRemoteCapture makes durable the capture receipt a caller has just read
// for a task, for byte retirement, which deletes bytes on a complete capture.
// It is called after a positive read and proves nothing about an absent record.
func (r *ReadOnlyStore) ProveRemoteCapture(ctx context.Context, id string) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return err
	}
	return r.store.acknowledgeDirectory(filepath.Join(r.store.Root, "remote-captures", id))
}

func (r *ReadOnlyStore) remoteTaskClosed(ctx context.Context, id string, inspect func(*TaskDir, context.Context) (*taskfacts.TaskInspection, error), load func(context.Context, *TaskDir) (lifetimeclosure.LifetimeEvidence, error)) (bool, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return false, err
	}
	exists, err := r.store.TaskEntryExists(id)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	inspection, err := inspect(td, ctx)
	if err != nil || !inspection.Terminal() {
		return false, err
	}
	// Inspect retains canonical full winner validation. Closure needs no log
	// descriptors or second pass over the same captured bytes.
	evidence, err := load(ctx, td)
	if lifetimeread.NotClosedOnly(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err = errors.Join(err, ctx.Err()); err != nil {
		return false, err
	}
	return closure.Closed(), nil
}

// RemoteReader preserves this installation's predicate registry for exact-root
// consumer evidence; it does not initialize or probe that root.
func (s *Store) RemoteReader(ctx context.Context, root string) (*ReadOnlyStore, error) {
	return OpenReadOnlyStoreContext(ctx, root, s.predicates)
}

// RemoteExecutionReleased shares the lock, like RunnerLeaseReleased, so that
// looking does not make another observer see a living runner.
func (r *ReadOnlyStore) RemoteExecutionReleased(ctx context.Context, id string) (released bool, resultErr error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	lock, err := r.store.openExistingLock(filepath.Join(r.store.Root, "tasks", id, ".run.lock"), filelease.LockLevelRun)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Close()) }()
	if err = lock.LockSHNonblockingContext(ctx); errors.Is(err, task.ErrLockBusy) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, lock.Unlock()
}

// RemoteReader opens a consumer root for the evidence chain this reader
// follows. The consumer reader keeps this reader's fault injection hook, so a
// test reaches the proofs issued in a root only the chain opens.
func (r *ReadOnlyStore) RemoteReader(ctx context.Context, root string) (*ReadOnlyStore, error) {
	consumer, err := OpenReadOnlyStoreContext(ctx, root, r.store.predicates)
	if err != nil {
		return nil, err
	}
	consumer.store.faultInjector = r.store.faultInjector
	return consumer, nil
}
