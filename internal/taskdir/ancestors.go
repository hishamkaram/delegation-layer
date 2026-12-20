package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfeatures"
	"golang.org/x/sys/unix"
)

const namespaceMutationLockName = "task-namespace.lock"

// connectorAncestors owns one operation's maintenance reference and independent
// mutation descriptor. Descendants settle first, then mutation, then maintenance.
type connectorAncestors struct {
	store               *Store
	mutation            *filelease.LockFile
	mutationHeld        bool
	maintenanceReleased bool
}

func (a *connectorAncestors) release() error {
	if a.mutation != nil {
		if a.mutationHeld {
			if err := a.mutation.Unlock(); err != nil {
				return err
			}
			a.mutationHeld = false
		}
		if err := a.mutation.CloseIdle(); err != nil {
			return err
		}
		a.mutation = nil
	}
	if !a.maintenanceReleased {
		if err := a.store.maintLock.Unlock(); err != nil {
			return err
		}
		a.maintenanceReleased = true
	}
	return nil
}

func (s *Store) beginConnectorMutationContext(ctx context.Context, exclusive bool) (result *connectorAncestors, resultErr error) {
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return nil, err
	}
	ancestors := &connectorAncestors{store: s}
	defer func() {
		if resultErr != nil {
			s.finishConnectorAncestors(&resultErr, ancestors)
		}
	}()
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return nil, err
	}
	if !connectorfeatures.Mutation(record.RequiredFeatures) {
		return ancestors, nil
	}
	ancestors.mutation, err = s.openExistingLock(filepath.Join(s.Root, namespaceMutationLockName), filelease.LockLevelNone)
	if err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("required namespace mutation lock: %w", err))
	}
	lock := ancestors.mutation.LockSHNonblockingContext
	if exclusive {
		lock = ancestors.mutation.LockEXNonblockingContext
	}
	if err = lock(ctx); err != nil {
		return nil, err
	}
	ancestors.mutationHeld = true
	return ancestors, nil
}

func (s *Store) finishConnectorAncestors(resultErr *error, ancestors *connectorAncestors) {
	if CleanupRetainsStore(*resultErr, s) {
		var child *ConnectorTaskCleanupError
		if errors.As(*resultErr, &child) && child.store == s {
			child.ancestors = ancestors
			return
		}
		var namespace *NamespaceCleanupError
		if errors.As(*resultErr, &namespace) && namespace.store == s && !namespace.ancestorsTransferred {
			namespace.ancestors = ancestors
			return
		}
		var control *ControlObservationCleanupError
		if errors.As(*resultErr, &control) && control.RetainedStore() == s {
			control.retainAncestor(ancestors)
			return
		}
		return
	}
	if err := ancestors.release(); err != nil {
		*resultErr = errors.Join(*resultErr, &ConnectorMaintenanceCleanupError{store: s, ancestors: ancestors, cause: err})
	}
}

func (s *Store) finishCreationNamespace(resultErr *error, namespace *filelease.LockFile) {
	if namespace == nil {
		return
	}
	var child *ConnectorTaskCleanupError
	if errors.As(*resultErr, &child) && child.store == s {
		// Creation takes namespace before admission. An unresolved admission
		// cleanup therefore retains namespace as another ancestor.
		child.creationNamespace = namespace
		return
	}
	*resultErr = errors.Join(*resultErr, s.closeNamespace(namespace))
}

func (s *Store) verifyNamespaceMutationLock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Passive integrity checks never create an inode or issue sync barriers.
	file, err := s.openFile(filepath.Join(s.Root, namespaceMutationLockName), unix.O_RDONLY)
	if err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("required namespace mutation lock: %w", err))
	}
	return errors.Join(file.Close(), ctx.Err())
}

// ConnectorMaintenanceCleanupError retains the exact ancestor lease after a
// failed ancestor release. Release retries cleanup only; it never grants new work.
type ConnectorMaintenanceCleanupError struct {
	store     *Store
	ancestors *connectorAncestors
	cause     error
}

func (e *ConnectorMaintenanceCleanupError) Error() string         { return e.cause.Error() }
func (e *ConnectorMaintenanceCleanupError) Unwrap() error         { return e.cause }
func (e *ConnectorMaintenanceCleanupError) RetainedStore() *Store { return e.store }
func (e *ConnectorMaintenanceCleanupError) Release() error {
	if e.store == nil {
		return nil
	}
	if err := e.ancestors.release(); err != nil {
		return err
	}
	e.store = nil
	return nil
}

func (s *Store) finishConnectorMaintenance(resultErr *error) {
	s.finishConnectorAncestors(resultErr, &connectorAncestors{store: s})
}
