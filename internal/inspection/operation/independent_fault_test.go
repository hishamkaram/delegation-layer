package operation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/prooffault"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// stagedContext is a caller context that expires only for a check made
// while the named journal function is running, so a cancellation or
// deadline arrives inside a transaction callback after its positive read.
type stagedContext struct {
	context.Context
	at string
}

func (c stagedContext) Err() error {
	if onStack(c.at) {
		return context.Canceled
	}
	return c.Context.Err()
}

// Deadline is earlier than any claim window the journal derives, so the
// claim's context keeps consulting it, and has passed inside the named
// function.
func (c stagedContext) Deadline() (time.Time, bool) {
	if onStack(c.at) {
		return time.Now().Add(-time.Second), true
	}
	return time.Now().Add(10 * time.Second), true
}

// onStack reports whether the named function of this package is running in
// the calling goroutine.
func onStack(name string) bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "/operation."+name) || strings.HasSuffix(frame.Function, "/operation.(*Operation)."+name) {
			return true
		}
		if !more {
			return false
		}
	}
}

// requireIndependentFault checks one context fault met inside a transaction
// callback after a positive read: with the read's proof failing it survives
// beside the uncertain durability; with the proof healthy it is the result.
func requireIndependentFault(t *testing.T, store *taskdir.Store, dir string, want error, run func() error) {
	t.Helper()
	store.SetFaultInjector(&prooffault.Directory{Dir: dir, Cause: errors.New("injected journal proof failure")})
	err := run()
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, want) {
		t.Fatalf("fault beside a failed proof = %v; want uncertain durability and %v", err, want)
	}
	if err = run(); errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, want) {
		t.Fatalf("fault beside a healthy proof = %v; want %v alone", err, want)
	}
}

// A load canceled after it read its request reports the cancellation even
// when proving that read fails.
func TestLoadCancellationSurvivesAFailedRequestProof(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	id := op.Request().IdentityID()
	opfixture.Must(t, op.Close())
	requireIndependentFault(t, store, filepath.Join(store.Root, "inspections", id), context.Canceled, func() error {
		loaded, loadErr := LoadOperationContext(stagedContext{Context: t.Context(), at: "readOperationRequestTx"}, store, id)
		if loadErr == nil {
			opfixture.Must(t, loaded.Close())
		}
		return loadErr
	})
}

// A replayed claim whose deadline passes after it read the existing claim
// reports the deadline even when proving that read fails.
func TestClaimDeadlineSurvivesAFailedClaimProof(t *testing.T) {
	store, op := startedCompletionOperation(t)
	requireIndependentFault(t, store, filepath.Join(store.Root, "inspections", op.Request().IdentityID()), context.DeadlineExceeded, func() error {
		_, claimErr := op.ClaimStartContext(stagedContext{Context: t.Context(), at: "claimContextErr"}, time.Unix(101, 0))
		return claimErr
	})
}

// A settlement confirmation canceled while it pins the store root, after it
// read the saved disposition, reports the cancellation even when proving
// that read fails.
func TestRootPinCancellationSurvivesAFailedDispositionProof(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	_, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	requireIndependentFault(t, store, filepath.Join(store.Root, "inspections", op.request.IdentityID()), context.Canceled, func() error {
		_, confirmErr := op.ConfirmMaintenanceDispositionContext(stagedContext{Context: t.Context(), at: "validateMaintenanceSubjectRootTx"}, pin, queue, challenge, native)
		return confirmErr
	})
}

// rootChangeContext changes the store's root, once, at a context check made
// while the named journal function is running: after the confirmation read
// the saved disposition and before it pins the root.
type rootChangeContext struct {
	context.Context
	at     string
	change func()
}

func (c rootChangeContext) Err() error {
	if onStack(c.at) {
		c.change()
	}
	return c.Context.Err()
}

// rootChange is one change to the store root, made once per confirmation
// and undone after it.
type rootChange struct {
	apply func(root string) error
	undo  func(root string) error
}

// confirmUnderRootChange confirms a saved maintenance disposition again
// while change is applied to the store root as the confirmation pins it,
// first with the disposition's proof failing and then with it healthy, and
// returns both results. The healthy proof begins by undoing the change.
func confirmUnderRootChange(t *testing.T, change rootChange) (failedProof, healthyProof error) {
	t.Helper()
	store, op, pin, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	_, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	applied := false
	apply := func() {
		if !applied {
			applied = true
			opfixture.Must(t, change.apply(store.Root))
		}
	}
	undo := func() {
		if applied {
			applied = false
			opfixture.Must(t, change.undo(store.Root))
		}
	}
	t.Cleanup(undo)
	confirm := func() error {
		defer undo()
		_, confirmErr := op.ConfirmMaintenanceDispositionContext(rootChangeContext{Context: t.Context(), at: "validateMaintenanceSubjectRootTx", change: apply}, pin, queue, challenge, native)
		return confirmErr
	}
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	store.SetFaultInjector(&prooffault.Directory{Dir: dir, Cause: errors.New("injected disposition proof failure")})
	failedProof = confirm()
	store.SetFaultInjector(&restoringProof{dir: dir, restore: undo})
	healthyProof = confirm()
	store.SetFaultInjector(nil)
	return failedProof, healthyProof
}

// restoringProof undoes the root change as the proof of dir begins, so a
// healthy proof is not refused by the change the pin observed.
type restoringProof struct {
	faultfixture.BaseFaultInjector
	dir     string
	restore func()
}

func (f *restoringProof) OnDirBarrier(path string) error {
	if path == f.dir {
		f.restore()
	}
	return nil
}

// A settlement confirmation whose store root no longer identifies its pin,
// observed after it read the saved disposition, withholds that identity
// verdict beside a failed proof and reports it once the proof succeeds.
func TestRootIdentityVerdictIsWithheldBesideAFailedDispositionProof(t *testing.T) {
	failed, healthy := confirmUnderRootChange(t, rootChange{
		apply: func(root string) error {
			if err := os.Rename(root, root+".pinned"); err != nil {
				return err
			}
			return os.Mkdir(root, 0o700)
		},
		undo: func(root string) error {
			if err := os.Remove(root); err != nil {
				return err
			}
			return os.Rename(root+".pinned", root)
		},
	})
	if !errors.Is(failed, prooferr.ErrUncertainDurability) || errors.Is(failed, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replaced root beside a failed proof = %v; want uncertain durability alone", failed)
	}
	if errors.Is(healthy, prooferr.ErrUncertainDurability) || !errors.Is(healthy, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replaced root beside a healthy proof = %v; want the identity mismatch", healthy)
	}
}

// A store root whose metadata became unsafe is an evidence finding: beside
// a failed proof of the disposition read before it, it is withheld, and it
// is reported once the proof succeeds.
func TestUnsafeRootVerdictIsWithheldBesideAFailedDispositionProof(t *testing.T) {
	failed, healthy := confirmUnderRootChange(t, rootChange{
		apply: func(root string) error { return os.Chmod(root, 0o755) },
		undo:  func(root string) error { return os.Chmod(root, 0o700) },
	})
	if !errors.Is(failed, prooferr.ErrUncertainDurability) || errors.Is(failed, task.ErrEvidenceFault) {
		t.Fatalf("unsafe root beside a failed proof = %v; want uncertain durability alone", failed)
	}
	if errors.Is(healthy, prooferr.ErrUncertainDurability) || !errors.Is(healthy, task.ErrEvidenceFault) {
		t.Fatalf("unsafe root beside a healthy proof = %v; want the evidence fault", healthy)
	}
}

// A store root that cannot be observed, here because its parent refuses
// search, is a native fault independent of the disposition read before it:
// it survives a failed proof beside uncertain durability.
func TestRootObservationFaultSurvivesAFailedDispositionProof(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser searches an unsearchable directory, so the root observation cannot be failed natively")
	}
	var parentMode os.FileMode
	failed, healthy := confirmUnderRootChange(t, rootChange{
		apply: func(root string) error {
			info, err := os.Stat(filepath.Dir(root))
			if err != nil {
				return err
			}
			parentMode = info.Mode().Perm()
			return os.Chmod(filepath.Dir(root), 0o000)
		},
		undo: func(root string) error { return os.Chmod(filepath.Dir(root), parentMode) },
	})
	if !errors.Is(failed, prooferr.ErrUncertainDurability) || !errors.Is(failed, os.ErrPermission) || errors.Is(failed, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unobservable root beside a failed proof = %v; want uncertain durability and the native fault", failed)
	}
	if errors.Is(healthy, prooferr.ErrUncertainDurability) || !errors.Is(healthy, os.ErrPermission) {
		t.Fatalf("unobservable root beside a healthy proof = %v; want the native fault alone", healthy)
	}
}
