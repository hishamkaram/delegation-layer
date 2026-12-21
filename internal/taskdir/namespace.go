package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/namespacerefusal"
)

func (s *Store) taskNamespaceContext(ctx context.Context, id string) (*filelease.LockFile, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	directory := filepath.Join(s.Root, "task-namespace")
	if err := s.mkdirContext(ctx, directory, s.faultInjector); err != nil {
		return nil, err
	}
	lock, err := s.openLock(filepath.Join(directory, id+".lock"), filelease.LockLevelNone)
	if err != nil {
		return nil, err
	}
	if err = lock.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return lock, nil
}

// NamespaceCleanupError retains namespace and its operation ancestor leases
// after an unlock fault. The caller may retry Release; it grants no new action.
type NamespaceCleanupError struct {
	store                *Store
	lock                 *filelease.LockFile
	cause                error
	namespaceReleased    bool
	namespaceClosed      bool
	ancestors            *connectorAncestors
	ancestorsTransferred bool
}

func (e *NamespaceCleanupError) Error() string         { return e.cause.Error() }
func (e *NamespaceCleanupError) Unwrap() error         { return e.cause }
func (e *NamespaceCleanupError) RetainedStore() *Store { return e.store }
func (e *NamespaceCleanupError) Release() error {
	if e.store == nil {
		return nil
	}
	if !e.namespaceReleased {
		if err := e.lock.Unlock(); err != nil {
			return err
		}
		e.namespaceReleased = true
	}
	if !e.namespaceClosed {
		if err := e.lock.CloseIdle(); err != nil {
			return err
		}
		e.namespaceClosed = true
	}
	if !e.ancestorsTransferred {
		if err := e.ancestors.release(); err != nil {
			return err
		}
	}
	e.store = nil
	return nil
}

func (s *Store) closeNamespace(lock *filelease.LockFile) error {
	if lock == nil {
		return nil
	}
	if err := lock.Unlock(); err != nil {
		return &NamespaceCleanupError{store: s, lock: lock, ancestors: &connectorAncestors{store: s}, cause: err}
	}
	return lock.CloseIdle()
}

func (s *Store) ReadNamespaceRefusalContext(ctx context.Context, id string) (*namespacerefusal.NamespaceRefusal, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	var refusal namespacerefusal.NamespaceRefusal
	err := s.readRecordContext(ctx, filepath.Join(s.Root, "task-refusals", id+".json"), &refusal)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = refusal.Validate(s.RootID, id); err != nil {
		return nil, err
	}
	if err = s.validateRefusedTaskFragmentsContext(ctx, id); err != nil {
		return nil, err
	}
	return &refusal, nil
}

func (r *ReadOnlyStore) ReadNamespaceRefusalContext(ctx context.Context, id string) (*namespacerefusal.NamespaceRefusal, error) {
	return r.store.ReadNamespaceRefusalContext(ctx, id)
}

// requireNamespaceUnrefusedContext serves callers that act on the answer. A
// refusal they stop on is proven durable first: a failed barrier is
// prooferr.ErrUncertainDurability instead of the refusal. Absence proves nothing.
func (s *Store) requireNamespaceUnrefusedContext(ctx context.Context, id string) error {
	refusal, err := s.ReadNamespaceRefusalContext(ctx, id)
	if err != nil {
		return err
	}
	if refusal == nil {
		return nil
	}
	if err = s.acknowledgeDirectory(filepath.Join(s.Root, "task-refusals")); err != nil {
		return err
	}
	return ErrNamespaceRefused
}

// FenceTaskNamespaceContext atomically fences absence. Existing entries are
// never touched here: partial proof uses its separate ordered owner path.
func (s *Store) FenceTaskNamespaceContext(ctx context.Context, id string, origin *taskorigin.GatewayOrigin) (result namespacerefusal.NamespaceResolution, resultErr error) {
	defer func() {
		if resultErr != nil {
			result = namespacerefusal.NamespaceResolution{Resolution: "unresolved"}
		}
	}()
	if err := s.RequireConnectorEnabled(ctx); err != nil {
		return result, err
	}
	if origin != nil {
		if err := taskorigin.ValidateGatewayOrigin(*origin); err != nil {
			return result, err
		}
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return result, err
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	namespace, err := s.taskNamespaceContext(ctx, id)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.closeNamespace(namespace)) }()
	if _, err = s.PinRootContext(ctx); err != nil {
		return result, err
	}
	refusal, err := s.ReadNamespaceRefusalContext(ctx, id)
	if err != nil {
		return result, err
	}
	if refusal != nil {
		verified, verifyErr := s.verifyNamespaceRefusalOwnedContext(ctx, id, refusal)
		if verifyErr != nil {
			return result, verifyErr
		}
		return namespacerefusal.Resolve(verified, origin)
	}
	exists, err := s.TaskEntryExists(id)
	if err != nil {
		return result, err
	}
	if exists {
		return namespacerefusal.NamespaceResolution{Resolution: "existing"}, nil
	}
	candidate := namespacerefusal.NamespaceRefusal{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: id, Origin: origin}
	return s.commitNamespaceRefusalContext(ctx, candidate)
}

func (s *Store) commitNamespaceRefusalContext(ctx context.Context, candidate namespacerefusal.NamespaceRefusal) (namespacerefusal.NamespaceResolution, error) {
	directory := filepath.Join(s.Root, "task-refusals")
	if err := s.mkdirContext(ctx, directory, s.faultInjector); err != nil {
		return namespacerefusal.NamespaceResolution{}, err
	}
	data, err := recordcodec.MarshalControl(candidate)
	if err != nil {
		return namespacerefusal.NamespaceResolution{}, err
	}
	if err = s.commitConnectorRecordContext(ctx, directory, candidate.TaskID+".json", data); err != nil {
		return namespacerefusal.NamespaceResolution{}, err
	}
	winner, err := s.verifyNamespaceRefusalOwnedContext(ctx, candidate.TaskID, &candidate)
	if err != nil {
		return namespacerefusal.NamespaceResolution{}, err
	}
	return namespacerefusal.NamespaceResolution{Resolution: "permanently_refused", Refusal: winner}, nil
}

// verifyNamespaceRefusalOwnedContext requires maintenance plus the existing
// namespace EX lease. It writes no record and syncs only existing evidence.
func (s *Store) verifyNamespaceRefusalOwnedContext(ctx context.Context, id string, expected *namespacerefusal.NamespaceRefusal) (*namespacerefusal.NamespaceRefusal, error) {
	if _, err := s.PinRootContext(ctx); err != nil {
		return nil, err
	}
	winner, err := s.ReadNamespaceRefusalContext(ctx, id)
	if err != nil {
		return nil, err
	}
	if winner == nil || !reflect.DeepEqual(winner, expected) {
		return nil, task.ErrInvariantFault
	}
	path := filepath.Join(s.Root, "task-refusals", id+".json")
	file, err := s.openFile(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	err = s.barrierConnectorEvidence(ctx, path, func() error { return diskbarrier.BarrierFile(file) })
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	for _, directory := range []string{filepath.Join(s.Root, "task-refusals"), filepath.Join(s.Root, "task-namespace"), s.Root} {
		if err = s.barrierConnectorEvidence(ctx, directory, func() error { return s.barrierDir(directory) }); err != nil {
			return nil, err
		}
	}
	verified, err := s.ReadNamespaceRefusalContext(ctx, id)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(verified, winner) {
		return nil, task.ErrInvariantFault
	}
	return verified, nil
}

func (s *Store) verifyExistingNamespaceRefusalContext(ctx context.Context, id string, expected *namespacerefusal.NamespaceRefusal) (result *namespacerefusal.NamespaceRefusal, resultErr error) {
	namespace, err := s.openExistingLock(filepath.Join(s.Root, "task-namespace", id+".lock"), filelease.LockLevelNone)
	if err != nil {
		return nil, err
	}
	if err = namespace.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, namespace.CloseIdle())
	}
	defer func() { resultErr = errors.Join(resultErr, s.closeNamespace(namespace)) }()
	return s.verifyNamespaceRefusalOwnedContext(ctx, id, expected)
}

// ReadDurableNamespaceRefusalContext performs a persistence verification barrier
// under existing exclusion only. No lock/directory/refusal creation, logical
// repair, submission or provider work is authorized by passive resolution.
func (r *ReadOnlyStore) ReadDurableNamespaceRefusalContext(ctx context.Context, id string) (result *namespacerefusal.NamespaceRefusal, resultErr error) {
	resultErr = r.withBorrowedConnectorStoreContext(ctx, func(store *Store) (operationErr error) {
		if err := store.maintLock.LockSHNonblockingContext(ctx); err != nil {
			return err
		}
		defer store.finishConnectorMaintenance(&operationErr)
		candidate, err := store.ReadNamespaceRefusalContext(ctx, id)
		if err != nil || candidate == nil {
			return err
		}
		result, err = store.verifyExistingNamespaceRefusalContext(ctx, id, candidate)
		return err
	})
	if resultErr != nil {
		return nil, resultErr
	}
	return result, nil
}
