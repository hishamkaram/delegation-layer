package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// ReadOnlyStore owns a rooted evidence reader, not execution or repair
// authority. Its private Store reuses the canonical record readers; callers
// cannot obtain its mutation methods or task control handles.
type ReadOnlyStore struct {
	store        *Store
	proofCleanup *readOnlyProofCleanup
}

// OpenReadOnlyStoreContext validates an existing root without filesystem
// capability probes, lock creation, initialization or repair.
func OpenReadOnlyStoreContext(ctx context.Context, root string, registry predicate.Registry) (*ReadOnlyStore, error) {
	store, err := readExistingStoreMetadataContext(ctx, root, registry)
	if err != nil {
		return nil, err
	}
	return &ReadOnlyStore{store: store}, nil
}

// SetFaultInjector sets the fault injection hook of this reader's own store,
// which shares none with the store that opened it.
func (r *ReadOnlyStore) SetFaultInjector(injector FaultInjector) {
	r.store.SetFaultInjector(injector)
}

// Root and RootID are the immutable validated scheduler storage binding.
func (r *ReadOnlyStore) Root() string { return r.store.Root }

func (r *ReadOnlyStore) RootID() string { return r.store.RootID }

// OpenTaskPayload opens only a result payload through this reader's retained
// root. The caller validates publication first and owns the read-only file.
func (r *ReadOnlyStore) OpenTaskPayload(ctx context.Context, id string, descriptor taskpayload.PayloadDescriptor) (_ *os.File, resultErr error) {
	defer r.classifyTaskRead(ctx, id, &resultErr)
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	if err := taskpayload.ValidatePayloadDescriptor(descriptor); err != nil {
		return nil, err
	}
	return r.store.openFile(filepath.Join(r.store.Root, "tasks", id, descriptor.Basename), os.O_RDONLY)
}

func (r *ReadOnlyStore) Close() error {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if r.store.closed {
		return nil
	}
	if err := r.closeProofCleanup(); err != nil {
		return err
	}
	r.store.closed = true
	return r.store.rootHandle.Close()
}

func (r *ReadOnlyStore) checkReadContext(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.store.closed {
		return os.ErrClosed
	}
	if r.proofCleanup != nil {
		return r.proofCleanup.cause
	}
	return nil
}

// borrowMaintenance uses the reader for the observed open, then lends only
// its root and metadata. Flock consults the borrower's hooks for its lifetime.
// The caller holds r.store.mu and retains ownership of the root handle.
func (r *ReadOnlyStore) borrowMaintenance(ctx context.Context) (*Store, error) {
	borrowed := new(Store)
	maintenance, err := openExistingStoreMaintenanceLock(ctx, r.store, borrowed.lockHooks)
	if err != nil {
		return nil, err
	}
	borrowed.Root, borrowed.RootID = r.store.Root, r.store.RootID
	borrowed.rootHandle, borrowed.predicates = r.store.rootHandle, r.store.predicates
	borrowed.maintLock, err = maintenance.Publish()
	if err != nil {
		return nil, errors.Join(err, maintenance.Discard())
	}
	borrowed.faultInjector = r.store.faultInjector
	return borrowed, nil
}
