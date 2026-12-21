package cancelcmd

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/submissionfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"golang.org/x/sys/unix"
)

// Fail only the stop writer's release, after it has proven the terminal
// outcome or prior request that suppresses a new stop.
type cancelWinnerRelease struct {
	faultfixture.BaseFaultInjector
	publisher               *taskdir.TaskDir
	duplicateID             string
	published, acknowledged bool
	failures, unlocks       int
	refuseReinspection      bool
}

func (f *cancelWinnerRelease) OnDirBarrier(path string) error {
	if path != f.publisher.Dir {
		return nil
	}
	if f.duplicateID == "" && !f.published {
		winner, cleanupErr, err := f.publisher.Collect(predicateref.FixturePredicateRef())
		f.published = winner != nil
		return errors.Join(cleanupErr, err)
	}
	if f.refuseReinspection && f.unlocks > 0 {
		return unix.ENOSPC
	}
	return nil
}

func (f *cancelWinnerRelease) OnAfterLinkDirBarrier(path string) error {
	expected := filepath.Join(f.publisher.Dir, "outcome.json")
	if f.duplicateID != "" {
		expected = filepath.Join(f.publisher.Dir, "stop", f.duplicateID+".request.json")
	}
	if path == expected {
		f.acknowledged = true
	}
	return nil
}

func (*cancelWinnerRelease) OnLockFileBarrier(string) error      { return nil }
func (*cancelWinnerRelease) OnLockParentDirBarrier(string) error { return nil }

func (f *cancelWinnerRelease) OnFlock(path string, operation int) error {
	if f.acknowledged && filepath.Base(path) == ".maintenance.lock" && operation == unix.LOCK_UN {
		f.unlocks++
		if f.unlocks <= f.failures {
			return unix.EIO
		}
	}
	return nil
}

func TestCancelLateWinnerPreservesMaintenanceRelease(t *testing.T) {
	for _, test := range []struct {
		name               string
		failures           int
		refuseReinspection bool
	}{
		{"terminal alone", 0, false},
		{"release failed", 1, false},
		{"release and reinspection failed", 2, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fault := &cancelWinnerRelease{failures: test.failures, refuseReinspection: test.refuseReinspection}
			store, result, err := cancelDuringPublication(t, fault)
			if !fault.published || !fault.acknowledged || fault.unlocks != 1 || result.Stop != nil {
				t.Fatalf("stop suppression = %+v, %v, fault=%+v", result, err, fault)
			}
			if test.refuseReinspection {
				if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, unix.ENOSPC) || errors.Is(err, task.ErrTerminalTask) || result.Inspection.Terminal() {
					t.Fatalf("unproven winner = %+v, %v", result, err)
				}
			} else if !result.Inspection.Terminal() {
				t.Fatalf("missing proven winner = %+v, %v", result, err)
			}
			requireCancelRelease(t, store, fault, err)
		})
	}
}

func TestCancelDuplicateWithFailedReleaseAndUnprovenFinalSeal(t *testing.T) {
	fault := &cancelWinnerRelease{duplicateID: strings.Repeat("7", 32), failures: 1, refuseReinspection: true}
	store, result, err := cancelDuringPublication(t, fault)
	requireCancelRelease(t, store, fault, err)
	if result.Stop != nil || !result.StopsRead || len(result.Stops) != 1 {
		t.Fatalf("duplicate cancellation = %+v, %v", result, err)
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, unix.ENOSPC) || errors.Is(err, task.ErrStopAlreadyRequested) {
		t.Fatalf("duplicate beside failed final seal proof: %v", err)
	}
}

func cancelDuringPublication(t *testing.T, fault *cancelWinnerRelease) (*taskdir.Store, Cancellation, error) {
	t.Helper()
	publisher, winner, _ := lifecyclefixture.NewAppTestTask(t, true)
	fault.publisher = winner
	if fault.duplicateID != "" {
		permit, err := winner.PrepareStopContext(t.Context(), fault.duplicateID, "user", time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
			t.Fatal(err)
		}
	}
	store, err := taskdir.OpenStore(publisher.Root)
	if err != nil {
		t.Fatal(err)
	}
	td, err := store.OpenTask(winner.TaskID)
	if err != nil {
		t.Fatal(errors.Join(err, store.Close()))
	}
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	store.SetFaultInjector(fault)
	result, err := CancelWithRequestIDContext(t.Context(), store.Root, td, fault.duplicateID, pueue.Options{}, installation.ExecutableLookup{}, nil)
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		var owner *taskdir.ConnectorMaintenanceCleanupError
		if errors.As(err, &owner) && owner.RetainedStore() == store {
			if releaseErr := owner.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		}
	})
	return store, result, err
}

// The initial read saw no submission. A rejection based on a guard first
// read afterwards needs its own directory proof before reaching the caller.
func TestCancelReprovesLateSubmissionRefusal(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	fault := submissionfixture.RefuseAfterLink(td.Dir, []byte(`{"a":1,"a":2}`))
	cancel := func() (Cancellation, error) {
		return CancelWithRequestIDContext(t.Context(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
	}
	store.SetFaultInjector(fault)
	result, err := cancel()
	store.SetFaultInjector(nil)
	if !fault.Linked() || fault.Err() != nil {
		t.Fatalf("late submission linked = %t, %v", fault.Linked(), fault.Err())
	}
	if result.Stop != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, controlrecord.ErrDuplicateKey) || fault.Proofs() != 2 {
		t.Errorf("late refusal after %d task directory proofs = %+v, %v", fault.Proofs(), result, err)
	}
	result, err = cancel()
	if result.Stop != nil || !errors.Is(err, controlrecord.ErrDuplicateKey) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven late refusal = %+v, %v", result, err)
	}
}

func requireCancelRelease(t *testing.T, store *taskdir.Store, fault *cancelWinnerRelease, err error) {
	t.Helper()
	if fault.failures == 0 {
		if err != nil {
			t.Fatalf("terminal alone: %v", err)
		}
		return
	}
	var owner *taskdir.ConnectorMaintenanceCleanupError
	if !errors.As(err, &owner) || !errors.Is(err, unix.EIO) || !taskdir.CleanupRetainsStore(err, store) {
		t.Fatalf("missing unlock EIO or release handle after %d unlock: %v", fault.unlocks, err)
	}
	if closeErr := store.Close(); !errors.Is(closeErr, task.ErrLockBusy) {
		t.Fatalf("close with outstanding release = %v", closeErr)
	}
	if fault.failures == 2 {
		if retry := owner.Release(); !errors.Is(retry, unix.EIO) || owner.RetainedStore() != store {
			t.Fatalf("failed retry lost custody: %v", retry)
		}
	}
	if retry := owner.Release(); retry != nil || owner.RetainedStore() != nil || fault.unlocks != fault.failures+1 {
		t.Fatalf("release after %d unlocks: %v", fault.unlocks, retry)
	}
}
