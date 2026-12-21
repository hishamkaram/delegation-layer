package offerread_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/internal/catalogfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"golang.org/x/sys/unix"
)

// runLockObserver records every flock on a task's .run.lock and can run a
// competing runner start at the instant an observer still holds the lock.
type runLockObserver struct {
	faultfixture.BaseFaultInjector
	operations []int
	// whileHeld runs once, when an observer is about to release the lock it
	// acquired; nil disables it.
	whileHeld func()
}

func (o *runLockObserver) OnLockFileBarrier(string) error { return nil }

func (o *runLockObserver) OnLockParentDirBarrier(string) error { return nil }

func (o *runLockObserver) OnFlock(path string, operation int) error {
	if filepath.Base(path) != ".run.lock" {
		return nil
	}
	o.operations = append(o.operations, operation)
	if operation == unix.LOCK_UN && o.whileHeld != nil {
		competing := o.whileHeld
		o.whileHeld = nil
		competing()
	}
	return nil
}

// A task that has neither a lifetime closure nor a terminated budget stop can
// still start its runner, so passive observation must not touch the runner's
// launch lock at all (#246).
func TestPendingObservationNeverTouchesRunLock(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	observer := &runLockObserver{}
	store.SetFaultInjector(observer)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	offer, err := offerread.ObserveTimeoutContinuationContext(t.Context(), store.Root, td, request, meta, catalogfixture.Native(t))
	if err != nil || offer != nil {
		t.Fatalf("pending task produced a continuation offer: %+v %v", offer, err)
	}
	if _, err = collection.CollectContext(t.Context(), store.Root, td, collection.CollectionOptions{Catalog: catalogfixture.Native(t)}); err != nil {
		t.Fatal(err)
	}
	if len(observer.operations) != 0 {
		t.Fatalf("passive observation of an unstarted task used .run.lock: %v", observer.operations)
	}
}

// Before #246 the observer's probe held .run.lock exclusively for an instant;
// a runner reaching PrepareStart in that instant failed with ErrLockBusy and
// its lifetime closed as interrupted. The competing start runs while the
// probe would hold the lock, so the race is deterministic.
func TestObservationCannotRefuseConcurrentRunnerStart(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	runner, err := store.OpenTask(td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := runner.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	var raced bool
	var startErr error
	var permit *taskdir.StartPermit
	observer := &runLockObserver{whileHeld: func() {
		raced = true
		permit, startErr = runner.PrepareStart(0)
	}}
	store.SetFaultInjector(observer)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	if _, err = offerread.ObserveTimeoutContinuationContext(t.Context(), store.Root, td, request, meta, catalogfixture.Native(t)); err != nil {
		t.Fatal(err)
	}
	store.SetFaultInjector(nil)
	if raced {
		if permit != nil {
			if releaseErr := permit.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		}
		t.Fatalf("observation held .run.lock while the runner could start; busy=%t start error: %v", errors.Is(startErr, task.ErrLockBusy), startErr)
	}
	permit, startErr = runner.PrepareStart(0)
	if startErr != nil {
		t.Fatalf("runner start after observation: %v", startErr)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
}
