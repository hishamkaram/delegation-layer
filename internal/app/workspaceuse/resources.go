package workspaceuse

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

// Resources owns cleanup for one coordinator invocation. The
// Store's native pin remains authoritative. Close stops at a failed
// prerequisite and retains
// every dependent handle. A callback's borrowed store is never closed here.
type Resources struct {
	store      *taskdir.Store
	ownsStore  bool
	resource   *workspaceresource.Resource
	childOwner *taskdir.LifetimeOwnerLease
	useOwner   *taskdir.LifetimeOwnerLease
	admission  *workspaceadmission.Admission
}

// Own transfers the store's cleanup to this invocation.
func Own(store *taskdir.Store) *Resources { return &Resources{store: store, ownsStore: true} }

// Borrow keeps the caller's store open after child cleanup.
func Borrow(store *taskdir.Store) *Resources { return &Resources{store: store} }

// Load opens this invocation's one resource. The caller borrows it until CloseAfter.
func (r *Resources) Load(ctx context.Context, id string) (*workspaceresource.Resource, error) {
	resource, err := workspaceresource.LoadResource(ctx, r.store, id)
	r.resource = resource
	return resource, err
}

// TryAcquire reports contention only when no handle or hard failure needs cleanup.
func (r *Resources) TryAcquire(ctx context.Context) (busy bool, err error) {
	owner, err := r.resource.TryAcquireUseOwner(ctx)
	r.useOwner = owner
	if owner != nil && err != nil {
		return false, err
	}
	if errors.Is(err, task.ErrLockBusy) && Retryable(err) {
		return true, nil
	}
	return false, err
}

// Reconcile resumes an existing obligation without waiting on the observer's
// use lease. The guardian and callback can both run while that observer waits.
func (r *Resources) Reconcile(ctx context.Context, id string, options workspacesubmission.OperationOptions) error {
	resource, err := r.Load(ctx, id)
	if err != nil {
		return err
	}
	busy, err := r.TryAcquire(ctx)
	if busy {
		return workspace.ErrPending
	}
	if err != nil {
		return err
	}
	return workspacecapture.ReconcileUse(ctx, r.store, resource, options)
}

func (r *Resources) CloseAfter(cause error) error {
	if prooferr.AnyErrorNode(cause, func(node error) bool {
		var child *workspaceadmission.AdmissionCleanupError
		if !errors.As(node, &child) || child == nil || !child.Admission().CleanupPending() {
			return false
		}
		r.admission = child.Admission()
		return true
	}) {
		return &CleanupError{owner: r, cause: cause}
	}
	if prooferr.AnyErrorNode(cause, func(node error) bool {
		var child *taskdir.LifetimeOwnerCleanupError
		if !errors.As(node, &child) || !child.Lease().RetainsStore(r.store) {
			return false
		}
		if lease := child.Lease(); lease != r.useOwner {
			r.childOwner = lease
		}
		return true
	}) {
		return &CleanupError{owner: r, cause: cause}
	}
	if err := r.close(); err != nil {
		return &CleanupError{owner: r, cause: err}
	}
	return nil
}

func (r *Resources) close() error {
	if r.admission != nil {
		if err := r.admission.Close(); err != nil {
			return err
		}
		r.admission = nil
	}
	if r.childOwner != nil {
		if err := r.childOwner.ReleaseWithError(nil); err != nil {
			return err
		}
		r.childOwner = nil
	}
	if r.useOwner != nil {
		if err := r.useOwner.ReleaseWithError(nil); err != nil {
			return err
		}
		r.useOwner = nil
	}
	if r.resource != nil {
		if err := r.resource.Close(); err != nil {
			return err
		}
		r.resource = nil
	}

	if r.ownsStore && r.store != nil {
		if err := r.store.Close(); err != nil {
			return err
		}
		r.store = nil
	}
	return nil
}

// A failed native close can be sticky. This error retains the exact handles
// and borrowed store without promising that a later cleanup attempt succeeds.
type CleanupError struct {
	owner *Resources
	cause error
}

func (e *CleanupError) Error() string {
	return "workspace command cleanup unresolved: " + e.cause.Error()
}

func (e *CleanupError) Unwrap() error { return e.cause }

func (e *CleanupError) AsCleanup(target any) bool {
	return taskdir.MatchStoreCleanup(e, target)
}

func (e *CleanupError) RetainedStore() *taskdir.Store {
	owner := e.owner
	if owner.admission.CleanupPending() || owner.childOwner.CleanupPending() || owner.useOwner.CleanupPending() || owner.resource != nil || (owner.ownsStore && owner.store != nil) {
		return owner.store
	}
	if prooferr.AnyErrorNode(e.cause, func(node error) bool {
		var lifetime *taskdir.LifetimeOwnerCleanupError
		if errors.As(node, &lifetime) && lifetime.Lease().RetainsStore(owner.store) {
			return true
		}
		var admission *workspaceadmission.AdmissionCleanupError
		if errors.As(node, &admission) && admission != nil && admission.Admission().CleanupPending() {
			return true
		}
		return false
	}) {
		return owner.store
	}
	return nil
}

// Cleanup explicitly settles every retained child before the coordinator's
// parent resources. Successful native settlement deduplicates repeated handles;
// a failure stops this call before another attempt or any parent release.
func (e *CleanupError) Cleanup() error {
	for {
		var child *taskdir.LifetimeOwnerLease
		prooferr.AnyErrorNode(e.cause, func(node error) bool {
			var cleanup *taskdir.LifetimeOwnerCleanupError
			if !errors.As(node, &cleanup) || !cleanup.Lease().RetainsStore(e.owner.store) {
				return false
			}
			child = cleanup.Lease()
			return true
		})
		if child == nil {
			break
		}
		if err := child.ReleaseWithError(nil); err != nil {
			return &CleanupError{owner: e.owner, cause: errors.Join(e.cause, err)}
		}
	}
	for {
		var child *workspaceadmission.Admission
		prooferr.AnyErrorNode(e.cause, func(node error) bool {
			var cleanup *workspaceadmission.AdmissionCleanupError
			if !errors.As(node, &cleanup) || cleanup == nil || !cleanup.Admission().CleanupPending() {
				return false
			}
			child = cleanup.Admission()
			return true
		})
		if child == nil {
			break
		}
		if err := child.Close(); err != nil {
			return &CleanupError{owner: e.owner, cause: errors.Join(e.cause, err)}
		}
	}
	if err := e.owner.close(); err != nil {
		return &CleanupError{owner: e.owner, cause: errors.Join(e.cause, err)}
	}
	return nil
}

// Expired reports whether err is only the observer's own expired
// view: ctx reached its deadline and every cause is retryable. A live or
// cancelled context, or a concrete fault joined with a deadline, is not.
func Expired(ctx context.Context, err error) bool {
	return errors.Is(ctx.Err(), context.DeadlineExceeded) && Retryable(err)
}

// Only this observer's expired view is retryable. An identity or storage fault
// joined with a deadline remains a failure rather than being hidden as pending.
func Retryable(err error) bool {
	var lifetimeCleanup *taskdir.LifetimeOwnerCleanupError
	var admissionCleanup *workspaceadmission.AdmissionCleanupError
	var commandCleanup *CleanupError
	if errors.As(err, &lifetimeCleanup) || errors.As(err, &admissionCleanup) || errors.As(err, &commandCleanup) {
		return false
	}
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, task.ErrLockBusy)
	})
}
