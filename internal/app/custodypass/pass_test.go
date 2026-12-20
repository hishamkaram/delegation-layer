package custodypass

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/custodypass/internal/coordinator"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// heldStoreObservers holds one observer handle per task on the shared store
// until every concurrent release has opened its own, as a public status may
// hold a task while maintenance releases it. Arrivals past the barrier pass
// straight through.
type heldStoreObservers struct {
	mu      sync.Mutex
	arrived int
	full    chan struct{}
}

func (h *heldStoreObservers) arrive() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.arrived++
	if h.arrived == coordinator.Workers {
		close(h.full)
	}
	return h.full
}

// TestConcurrentTaskCustodyReleasesShareOneStore runs the production
// coordinator with the canonical per-task release over one shared store. Each
// release first opens an observer handle of its task and waits until
// coordinator.Workers observers are open at once; only then does the
// canonical release open its own handle of the same task, release the exact
// recorded pool and close that handle, while the observer handle stays open.
// Every closed task is released, the open lifetime is kept, and once the
// observers close every descriptor is returned. The watchdog only escapes a
// hang: firing is a failure, and the coordinator is still joined.
func TestConcurrentTaskCustodyReleasesShareOneStore(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	// Registered before any task, so the store closes after their handles.
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	shared := custodyfixture.NewPlacement(t)
	var ids []string
	var closed []*lifetimerecord.LifetimeRegistrationRecord
	for _, digit := range []string{"2", "3", "4", "5", "7", "8", "9"} {
		closed = append(closed, custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID(digit), shared, lifetimerecord.LifetimeTerminationCompleted))
		ids = append(ids, custodyfixture.TaskID(digit))
	}
	open := custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID("6"), shared, custodyfixture.LifetimeOpen)
	ids = append(ids, open.TaskID)

	descriptors := custodyfixture.OpenDescriptorCount(t)
	barrier := &heldStoreObservers{full: make(chan struct{})}
	var observerFaults []error
	var observerMu sync.Mutex
	release := func(ctx context.Context, id string) error {
		observer, openErr := store.OpenTask(id)
		if openErr != nil {
			return openErr
		}
		defer func() {
			observerMu.Lock()
			defer observerMu.Unlock()
			if closeErr := observer.Close(); closeErr != nil {
				observerFaults = append(observerFaults, closeErr)
			}
		}()
		select {
		case <-barrier.arrive():
		case <-time.After(custodyfixture.Watchdog):
			return fmt.Errorf("%w: fewer than %d releases overlapped", custodyfixture.ErrWatchdog, coordinator.Workers)
		}
		return releaseStoredTaskCustody(ctx, store, id, nil)
	}
	if err = coordinator.Release(t.Context(), ids, release); err != nil {
		t.Fatal(err)
	}
	if len(observerFaults) != 0 {
		t.Fatalf("observer handles failed to close: %v", observerFaults)
	}
	if after := custodyfixture.OpenDescriptorCount(t); after != descriptors {
		t.Fatalf("concurrent releases left %d descriptors open, want %d", after, descriptors)
	}
	for _, registration := range closed {
		if custodyfixture.Pending(t, registration) {
			t.Fatalf("closed task %s kept custody", registration.TaskID)
		}
	}
	if !custodyfixture.Pending(t, open) {
		t.Fatal("an open lifetime sharing the pool was released")
	}
}
