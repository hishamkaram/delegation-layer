package taskdir

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/closureobservation"
)

// ConnectorTaskCleanupError retains the exact task exclusions and their
// operation ancestor leases after cleanup fails. Release grants no work.
type ConnectorTaskCleanupError struct {
	store                     *Store
	task                      *TaskDir
	owner                     *LifetimeOwnerLease
	admissionHeld, runHeld    bool
	ancestors                 *connectorAncestors
	creationNamespace         *filelease.LockFile
	creationNamespaceReleased bool
	cause                     error
}

func (e *ConnectorTaskCleanupError) Error() string         { return e.cause.Error() }
func (e *ConnectorTaskCleanupError) Unwrap() error         { return e.cause }
func (e *ConnectorTaskCleanupError) RetainedStore() *Store { return e.store }
func (e *ConnectorTaskCleanupError) releaseTaskExclusions() error {
	if CleanupRetainsStore(e.cause, e.store) {
		return e.cause
	}
	if e.runHeld {
		if err := e.task.runLock.Unlock(); err != nil {
			return err
		}
		e.runHeld = false
	}
	if e.owner != nil {
		if err := e.owner.Release(); err != nil {
			return err
		}
		e.owner = nil
	}
	if e.admissionHeld {
		if err := e.task.admissionLock.Unlock(); err != nil {
			return err
		}
		e.admissionHeld = false
	}
	return nil
}

func (e *ConnectorTaskCleanupError) Release() error {
	if e.store == nil {
		return nil
	}
	if err := e.releaseTaskExclusions(); err != nil {
		return err
	}
	if err := e.task.Close(); err != nil {
		return err
	}
	if e.creationNamespace != nil {
		if !e.creationNamespaceReleased {
			if err := e.creationNamespace.Unlock(); err != nil {
				return err
			}
			e.creationNamespaceReleased = true
		}
		if err := e.creationNamespace.CloseIdle(); err != nil {
			return err
		}
		e.creationNamespace = nil
	}
	if err := e.ancestors.release(); err != nil {
		return err
	}
	e.store = nil
	return nil
}

func (td *TaskDir) withConnectorTaskExclusionContext(ctx context.Context, createOwner bool, operation func() error) (resultErr error) {
	return td.withTaskObservationExclusionContext(ctx, createOwner, false, operation)
}

func (td *TaskDir) withTaskObservationExclusionContext(ctx context.Context, createOwner, preparationOnly bool, operation func() error) (resultErr error) {
	cleanup := &ConnectorTaskCleanupError{store: td.store, task: td, ancestors: &connectorAncestors{store: td.store}}
	defer func() {
		cleanup.cause = resultErr
		// Transfer the ancestor lease from a nested namespace cleanup to this
		// wider cleanup owner. Namespace Release must settle first, while this
		// owner keeps maintenance held through lifetime and admission release.
		prooferr.AnyErrorNode(resultErr, func(node error) bool {
			var namespace *NamespaceCleanupError
			if errors.As(node, &namespace) && namespace.RetainedStore() == td.store {
				namespace.ancestorsTransferred = true
			}
			return false
		})
		if err := cleanup.releaseTaskExclusions(); err != nil {
			cleanup.cause = errors.Join(resultErr, err)
			resultErr = cleanup
		}
	}()
	if err := td.admissionLock.LockEXNonblockingContext(ctx); err != nil {
		if !createOwner {
			return closureobservation.Classify(err, executionclosure.ConnectorClosureMissingOwner, CleanupFault(err))
		}
		return err
	}
	cleanup.admissionHeld = true
	var err error
	cleanup.owner, err = td.tryAcquireLifetimeOwner(ctx, createOwner)
	if preparationOnly && task.RecordAbsent(err) {
		err = nil
	}
	if err != nil {
		if !createOwner {
			return closureobservation.Classify(err, executionclosure.ConnectorClosureMissingOwner, CleanupFault(err))
		}
		return err
	}
	if err = td.runLock.LockEXNonblockingContext(ctx); err != nil {
		if !createOwner {
			return closureobservation.Classify(err, executionclosure.ConnectorClosureMissingOwner, CleanupFault(err))
		}
		return err
	}
	cleanup.runHeld = true
	return operation()
}
