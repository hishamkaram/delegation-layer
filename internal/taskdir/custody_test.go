package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/treefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestLifetimeOwnerReleaseIsIdempotent(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	testassert.Must(t, owner.Release())
}

func TestLifetimeOwnerDuplicatesHeldControlLeases(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	duplicates, err := owner.DuplicateControlLeaseFiles()
	testassert.Must(t, err)
	if len(duplicates) != 2 {
		t.Fatalf("control lease descriptor count = %d, want 2", len(duplicates))
	}
	for _, duplicate := range duplicates {
		testassert.Must(t, duplicate.Close())
	}
	if _, err = ownerlease.Acquire(t.Context(), t, td.TryAcquireLifetimeOwnerContext); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("duplicating leases released the lifetime owner: %v", err)
	}
	testassert.Must(t, owner.Release())
	if _, err = owner.DuplicateControlLeaseFiles(); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatalf("released owner supplied control leases: %v", err)
	}
	reacquired, err := ownerlease.Acquire(t.Context(), t, td.TryAcquireLifetimeOwnerContext)
	testassert.Must(t, err)
	testassert.Must(t, reacquired.Release())
}

func TestLifetimeOwnerReleaseRetriesOwnerClose(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })

	closeErr := errors.New("injected lifetime owner close failure")
	fault := &lifetimeOwnerReleaseFault{
		failPath: lifetimepath.OwnerLockName,
		failures: []error{closeErr},
	}
	store.SetFaultInjector(fault)
	releaseErr := owner.Release()
	if !errors.Is(releaseErr, closeErr) {
		t.Fatalf("first release error = %v, want injected owner close failure (calls=%v)", releaseErr, fault.calls)
	}
	if got := fault.unlockCalls(lifetimepath.OwnerLockName); got != 1 {
		t.Fatalf("owner unlock calls after failed release = %d, want 1", got)
	}
	if got := fault.unlockCalls(".maintenance.lock"); got != 1 {
		t.Fatalf("maintenance unlock calls after owner close failure = %d, want 1", got)
	}
	probe, err := store.openExistingLock(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.OwnerLockName), filelease.LockLevelRun)
	testassert.Must(t, err)
	if err = probe.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("owner remained acquirable after close failure: %v", err)
	}
	testassert.Must(t, probe.Close())

	testassert.Must(t, owner.Release())
	if got := fault.unlockCalls(lifetimepath.OwnerLockName); got != 2 {
		t.Fatalf("owner unlock calls after retry = %d, want 2", got)
	}
	if got := fault.unlockCalls(".maintenance.lock"); got != 1 {
		t.Fatalf("maintenance unlock calls after owner close retry = %d, want 1", got)
	}
	testassert.Must(t, owner.Release())
	if got := fault.unlockCalls(lifetimepath.OwnerLockName); got != 2 {
		t.Fatalf("owner unlock calls after idempotent release = %d, want 2", got)
	}

	reacquired, err := ownerlease.Acquire(t.Context(), t, td.TryAcquireLifetimeOwnerContext)
	testassert.Must(t, err)
	testassert.Must(t, reacquired.Release())
}

func TestLifetimeOwnerReleaseRetriesMaintenanceUnlock(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })

	unlockErr := errors.New("injected maintenance unlock failure")
	fault := &lifetimeOwnerReleaseFault{
		failPath: ".maintenance.lock",
		failures: []error{unlockErr},
	}
	store.SetFaultInjector(fault)
	if err = owner.Release(); !errors.Is(err, unlockErr) {
		t.Fatalf("first release error = %v, want injected maintenance unlock failure", err)
	}
	if got := fault.unlockCalls(lifetimepath.OwnerLockName); got != 1 {
		t.Fatalf("owner unlock calls after failed maintenance unlock = %d, want 1", got)
	}
	if got := fault.unlockCalls(".maintenance.lock"); got != 1 {
		t.Fatalf("maintenance unlock calls after failed release = %d, want 1", got)
	}
	other, err := OpenStore(store.Root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	if err = other.maintLock.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("maintenance lock was released after injected failure: %v", err)
	}

	testassert.Must(t, owner.Release())
	if got := fault.unlockCalls(lifetimepath.OwnerLockName); got != 1 {
		t.Fatalf("owner unlock calls after maintenance retry = %d, want 1", got)
	}
	if got := fault.unlockCalls(".maintenance.lock"); got != 2 {
		t.Fatalf("maintenance unlock calls after retry = %d, want 2", got)
	}
	testassert.Must(t, owner.Release())
	if got := fault.unlockCalls(lifetimepath.OwnerLockName); got != 1 {
		t.Fatalf("owner unlock calls after idempotent release = %d, want 1", got)
	}
	if got := fault.unlockCalls(".maintenance.lock"); got != 2 {
		t.Fatalf("maintenance unlock calls after idempotent release = %d, want 2", got)
	}

	testassert.Must(t, other.maintLock.LockEXNonblocking())
	testassert.Must(t, other.maintLock.Unlock())
}

type lifetimeOwnerReleaseFault struct {
	faultfixture.BaseFaultInjector
	failPath string
	failures []error
	calls    map[string]int
}

func (f *lifetimeOwnerReleaseFault) OnLockFileBarrier(string) error {
	return nil
}

func (f *lifetimeOwnerReleaseFault) OnLockParentDirBarrier(string) error {
	return nil
}

func (f *lifetimeOwnerReleaseFault) OnFlock(path string, operation int) error {
	if operation != unix.LOCK_UN {
		return nil
	}
	if f.calls == nil {
		f.calls = make(map[string]int)
	}
	name := filepath.Base(path)
	f.calls[name]++
	if name != f.failPath || len(f.failures) == 0 {
		return nil
	}
	err := f.failures[0]
	f.failures = f.failures[1:]
	return err
}

func (f *lifetimeOwnerReleaseFault) unlockCalls(name string) int {
	return f.calls[name]
}

func TestTryAcquireLifetimeOwnerContextRejectsCancellationBeforeMutation(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := td.TryAcquireLifetimeOwnerContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquisition error = %v, want context canceled", err)
	}
	if _, err := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled acquisition changed lifetime state: %v", err)
	}
}

func TestAcquireLifetimeOwnerRejectsCancellationBeforeMutation(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := td.AcquireLifetimeOwner(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquisition error = %v, want context canceled", err)
	}
	if _, err := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled acquisition changed lifetime state: %v", err)
	}
}

func TestRegisteredLifetimeBlocksQueueEndUntilScopeIsEmpty(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-v1",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	_, err = td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:test",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	testassert.Must(t, err)
	worker, err := td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
		PID: 701, ProcessStart: "worker-start", BootID: "boot-token",
	})
	testassert.Must(t, err)
	workerDigest, err := td.LifetimeWorkerDigest()
	testassert.Must(t, err)
	start := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, start.Release())
	requestID := "budget"
	permit, err := td.PrepareStop(requestID, "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), requestID, stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}))
	facts := stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}
	// The live owner is still held: the observation waits for it and records
	// nothing, so only the end of its own wait returns.
	waiting, stopWaiting := context.WithCancel(t.Context())
	defer stopWaiting()
	previous := store.FaultInjector()
	store.SetFaultInjector(&partialOwnerFault{cancel: stopWaiting})
	err = td.RecordStopObservationContext(waiting, requestID, facts)
	store.SetFaultInjector(previous)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("queue end under a live lifetime owner error = %v, want its wait to end by cancellation", err)
	}
	if _, readErr := td.ReadStopObservation(requestID); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("queue end under a live lifetime owner recorded an observation: %v", readErr)
	}
	_, err = td.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	if err = td.RecordStopObservationContext(t.Context(), requestID, facts); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("queue end without exact worker Wait error = %v, want ErrSessionBusy", err)
	}
	waitOwner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	_, err = td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     new(0),
	})
	testassert.Must(t, err)
	testassert.Must(t, waitOwner.Release())
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), requestID, facts))
}

type partialOwnerFault struct {
	faultfixture.BaseFaultInjector
	maintenance bool
	owner       bool
	cancel      context.CancelFunc
	cause       error
}

func (*partialOwnerFault) OnLockFileBarrier(string) error      { return nil }
func (*partialOwnerFault) OnLockParentDirBarrier(string) error { return nil }
func (f *partialOwnerFault) OnFlock(path string, operation int) error {
	name := filepath.Base(path)
	if name == controlLifetimeOwnerLockName || name == lifetimepath.OwnerLockName {
		if operation&unix.LOCK_EX != 0 && f.cancel != nil {
			f.cancel()
		}
		if operation == unix.LOCK_UN && f.owner {
			return f.cause
		}
	}
	if name == ".maintenance.lock" && operation == unix.LOCK_UN && f.maintenance {
		return f.cause
	}
	return nil
}

func partialLifetimeSubject(t *testing.T, kind string) (*storefixture.Owner[*Store], func(context.Context, bool) (*LifetimeOwnerLease, error), *LifetimeOwnerLease) {
	t.Helper()
	fixture := storefixture.NewOwner(t, InitStore)
	other := fixture.Other(t, fixture.Primary().Root, OpenStore)
	var controls []*ControlDir
	var tasks []*TaskDir
	var held *LifetimeOwnerLease
	t.Cleanup(func() {
		var closeErr error
		closeErr = errors.Join(closeErr, held.Release())
		for _, td := range tasks {
			closeErr = errors.Join(closeErr, td.Close())
		}
		for _, control := range controls {
			closeErr = errors.Join(closeErr, control.Close())
		}
		if closeErr != nil {
			fixture.Retain()
			t.Error(closeErr)
		}
	})
	if kind == "control" {
		control, err := fixture.Primary().OpenInfrastructureContext(t.Context(), true)
		if control != nil {
			controls = append(controls, control)
		}
		testassert.Must(t, err)
		peer, err := other.OpenInfrastructureContext(t.Context(), false)
		if peer != nil {
			controls = append(controls, peer)
		}
		testassert.Must(t, err)
		held, err = peer.AcquireLifetimeOwner(t.Context())
		testassert.Must(t, err)
		return fixture, func(ctx context.Context, nonblocking bool) (*LifetimeOwnerLease, error) {
			return control.acquireLifetimeOwner(ctx, nonblocking)
		}, held
	}
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	td, err := fixture.Primary().CreateTask(req.TaskID, req, brief, meta)
	if td != nil {
		tasks = append(tasks, td)
	}
	testassert.Must(t, err)
	peer, err := other.OpenTask(req.TaskID)
	if peer != nil {
		tasks = append(tasks, peer)
	}
	testassert.Must(t, err)
	held, err = peer.AcquireLifetimeOwner(t.Context())
	testassert.Must(t, err)
	return fixture, func(ctx context.Context, nonblocking bool) (*LifetimeOwnerLease, error) {
		if nonblocking {
			return td.TryAcquireLifetimeOwnerContext(ctx)
		}
		return td.AcquireLifetimeOwner(ctx)
	}, held
}

func TestLifetimePartialAcquisitionRetainsMaintenanceOnBusy(t *testing.T) {
	for _, kind := range []string{"control", "task"} {
		for _, nonblocking := range []bool{true, false} {
			name := kind + "-blocking"
			if nonblocking {
				name = kind + "-try"
			}
			t.Run(name, func(t *testing.T) {
				assertPartialMaintenanceBusy(t, kind, nonblocking)
			})
		}
	}
}

func TestLifetimePartialAcquisitionRetainsCanceledOwnerClose(t *testing.T) {
	for _, kind := range []string{"control", "task"} {
		t.Run(kind, func(t *testing.T) {
			assertPartialCanceledOwner(t, kind)
		})
	}
}

func TestLifetimePartialConsumerPreservesBusyCleanup(t *testing.T) {
	for _, name := range []string{"stop-observation", "unlaunched-proof"} {
		t.Run(name, func(t *testing.T) {
			assertPartialBusyConsumer(t, name)
		})
	}
}

func TestLifetimePartialReleaseDoesNotRetryTypedFailure(t *testing.T) {
	fixture, acquire, held := partialLifetimeSubject(t, "control")
	testassert.Must(t, held.Release())
	lease, err := acquire(t.Context(), true)
	testassert.Must(t, err)
	fault := &partialOwnerFault{maintenance: true, cause: task.ErrLockBusy}
	fixture.Primary().SetFaultInjector(fault)
	t.Cleanup(func() {
		fault.maintenance = false
		if closeErr := lease.Release(); closeErr != nil {
			fixture.Retain()
			t.Error(closeErr)
		}
	})
	primary := errors.New("work failed")
	failed := lease.ReleaseWithError(primary)
	fault.maintenance = false
	preserved := lease.ReleaseWithError(failed)
	var cleanup *LifetimeOwnerCleanupError
	if !errors.As(preserved, &cleanup) || cleanup.Lease() != lease || !lease.CleanupPending() {
		t.Fatal("typed failure triggered an implicit cleanup retry")
	}
	if !errors.Is(preserved, primary) || !errors.Is(preserved, task.ErrLockBusy) {
		t.Fatal("original work/release causes lost")
	}
	testassert.Must(t, lease.Release())
	if !errors.Is(lease.ReleaseWithError(failed), primary) {
		t.Fatal("explicit cleanup erased historical work failure")
	}
}

func assertPartialMaintenanceBusy(t *testing.T, kind string, nonblocking bool) {
	t.Helper()
	fixture, acquire, _ := partialLifetimeSubject(t, kind)
	fault := &partialOwnerFault{maintenance: true, cause: errors.New("maintenance unwind fault")}
	fixture.Primary().SetFaultInjector(fault)
	var partial *LifetimeOwnerLease
	t.Cleanup(func() {
		fault.maintenance = false
		var cleanupErr error
		if partial != nil {
			cleanupErr = partial.Release()
		} else {
			// Pre-fix/counterfactual rescue: this attempt acquired exactly one SH
			// on this Store, while the busy owner uses a separate Store/OFD.
			cleanupErr = fixture.Primary().maintLock.Unlock()
		}
		if cleanupErr != nil {
			fixture.Retain()
			t.Error(cleanupErr)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !nonblocking {
		fault.cancel = cancel
	}
	var err error
	partial, err = acquire(ctx, nonblocking)
	expected := error(context.Canceled)
	if nonblocking {
		expected = task.ErrLockBusy
	}
	if !errors.Is(err, expected) || !errors.Is(err, fault.cause) {
		t.Fatalf("primary/unwind error lost: %v", err)
	}
	if partial == nil {
		t.Fatal("maintenance SH cleanup owner discarded")
	}
	var cleanup *LifetimeOwnerCleanupError
	if !errors.As(err, &cleanup) || cleanup.Lease() != partial {
		t.Fatal("error did not retain exact partial handle")
	}
	if !partial.RetainsStore(fixture.Primary()) || partial.RetainsStore(fixture.FirstPeer()) {
		t.Fatal("original borrowed Store lifetime lost")
	}
	assertPartialCannotExport(t, partial)

	fault.maintenance = false
	testassert.Must(t, partial.Release())
	if partial.RetainsStore(fixture.Primary()) {
		t.Fatal("released partial still retains original Store")
	}
	// Fixture cleanup closes subject handles first, then proves Store.Close.
}

func assertPartialCanceledOwner(t *testing.T, kind string) {
	t.Helper()
	fixture, acquire, held := partialLifetimeSubject(t, kind)
	testassert.Must(t, held.Release())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := &partialOwnerFault{maintenance: true, owner: true, cancel: cancel, cause: errors.New("partial owner unwind fault")}
	fixture.Primary().SetFaultInjector(fault)
	var partial *LifetimeOwnerLease
	t.Cleanup(func() {
		fault.owner = false
		fault.maintenance = false
		if partial != nil {
			if err := partial.Release(); err != nil {
				fixture.Retain()
				t.Error(err)
			}
		}
	})
	var err error
	partial, err = acquire(ctx, true)
	var cleanup *LifetimeOwnerCleanupError
	if partial == nil || !errors.As(err, &cleanup) || cleanup.Lease() != partial || !errors.Is(err, context.Canceled) || !errors.Is(err, fault.cause) {
		t.Fatalf("owner-close failure discarded resource/causes: %v", err)
	}
	assertPartialCannotExport(t, partial)
	fault.owner = false
	fault.maintenance = false
	blocked, busyErr := acquire(t.Context(), true)
	if blocked != nil {
		t.Cleanup(func() {
			if closeErr := blocked.Release(); closeErr != nil {
				fixture.Retain()
				t.Error(closeErr)
			}
		})
	}
	if !errors.Is(busyErr, task.ErrLockBusy) {
		t.Fatalf("partial lost native EX before retry: %v", busyErr)
	}
	testassert.Must(t, partial.Release())
	next, err := acquire(t.Context(), true)
	if next != nil {
		t.Cleanup(func() {
			if closeErr := next.Release(); closeErr != nil {
				fixture.Retain()
				t.Error(closeErr)
			}
		})
	}
	testassert.Must(t, err)
	testassert.Must(t, next.Release())
}

func assertPartialBusyConsumer(t *testing.T, name string) {
	t.Helper()
	fixture := storefixture.NewOwner(t, InitStore)
	peerStore := fixture.Other(t, fixture.Primary().Root, OpenStore)
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	var td, peer *TaskDir
	var held *LifetimeOwnerLease
	var err error
	fault := &partialOwnerFault{maintenance: true, cause: errors.New("consumer cleanup fault")}
	var cleanup *LifetimeOwnerCleanupError
	t.Cleanup(func() {
		fault.maintenance = false
		var closeErr error
		if cleanup != nil {
			closeErr = cleanup.Lease().Release()
		}
		closeErr = errors.Join(closeErr, held.Release())
		if peer != nil {
			closeErr = errors.Join(closeErr, peer.Close())
		}
		if td != nil {
			closeErr = errors.Join(closeErr, td.Close())
		}
		if closeErr != nil {
			fixture.Retain()
			t.Error(closeErr)
		}
	})
	td, err = fixture.Primary().CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	peer, err = peerStore.OpenTask(req.TaskID)
	testassert.Must(t, err)
	held, err = ownerlease.Acquire(t.Context(), t, peer.AcquireLifetimeOwner)
	testassert.Must(t, err)
	fixture.Primary().SetFaultInjector(fault)
	// The stop observation waits for the owner, so its wait ends by
	// cancellation; the unlaunched proof probes and ends on the busy lock.
	primary := task.ErrLockBusy
	if name == "stop-observation" {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		fault.cancel = cancel
		primary = context.Canceled
		err = td.RecordStopObservationContext(ctx, "unused", stopfacts.StopObservationFacts{Terminated: true, State: "ended"})
	} else {
		_, _, err = td.ProveUnlaunchedTaskReferenceContext(t.Context())
	}
	if !errors.As(err, &cleanup) || !errors.Is(err, primary) || !errors.Is(err, fault.cause) {
		t.Fatalf("busy partial cleanup was hidden: %v", err)
	}
	if !cleanup.Lease().CleanupPending() || !cleanup.Lease().RetainsStore(fixture.Primary()) {
		t.Fatal("consumer lost original Store/lease")
	}
	fault.maintenance = false
	testassert.Must(t, cleanup.Lease().Release())
	if cleanup.Lease().CleanupPending() {
		t.Fatal("completed cleanup still pending")
	}
}

func assertPartialCannotExport(t *testing.T, partial *LifetimeOwnerLease) {
	t.Helper()
	files, dupErr := partial.DuplicateControlLeaseFiles()
	for _, file := range files {
		testassert.Must(t, file.Close())
	}
	if dupErr == nil || len(files) != 0 {
		t.Fatal("failed-release handle exported native locks")
	}
}

func TestControlLifetimeOwnerExcludesAnotherOwner(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	taskID := strings.Repeat("a", 32)
	first, err := store.OpenInspection(taskID, true)
	testassert.Must(t, err)
	var second *ControlDir
	t.Cleanup(func() {
		closeErr := first.Close()
		if second != nil {
			closeErr = errors.Join(closeErr, second.Close())
		}
		testassert.Must(t, closeErr)
	})
	second, err = store.OpenInspection(taskID, false)
	testassert.Must(t, err)

	owner, err := ownerlease.Acquire(t.Context(), t, first.AcquireLifetimeOwner)
	testassert.Must(t, err)
	if _, err = os.Stat(filepath.Join(first.dir, controlLifetimeOwnerLockName)); err != nil {
		t.Fatalf("lifetime owner lock was not durable: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	other, err := second.AcquireLifetimeOwner(ctx)
	if other != nil {
		t.Fatal("second lifetime owner acquired the lease")
	}
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("second lifetime owner error = %v, want bounded busy deadline", err)
	}
	testassert.Must(t, owner.Release())
}

func TestControlLifetimeOwnerReleaseIsIdempotent(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	taskID := strings.Repeat("b", 32)
	control, err := store.OpenInspection(taskID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })

	owner, err := ownerlease.Acquire(t.Context(), t, control.AcquireLifetimeOwner)
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	testassert.Must(t, owner.Release())

	second, err := ownerlease.Acquire(t.Context(), t, control.AcquireLifetimeOwner)
	testassert.Must(t, err)
	testassert.Must(t, second.Release())
}

func TestControlLifetimeOwnerCloseRace(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInspection(strings.Repeat("c", 32), true)
	testassert.Must(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, control.AcquireLifetimeOwner)
	testassert.Must(t, err)

	closeResult := make(chan error, 1)
	releaseResult := make(chan error, 1)
	go func() { closeResult <- control.Close() }()
	go func() { releaseResult <- owner.Release() }()

	timer := time.NewTimer(hanglimit.Duration)
	defer timer.Stop()
	for name, result := range map[string]<-chan error{
		"close":   closeResult,
		"release": releaseResult,
	} {
		select {
		case err = <-result:
			if err != nil {
				t.Fatalf("%s returned error: %v", name, err)
			}
		case <-timer.C:
			t.Fatalf("%s did not complete", name)
		}
	}
	testassert.Must(t, owner.Release())
}

func TestControlLifetimeOwnerRejectsCanceledContext(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInspection(strings.Repeat("d", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	owner, err := control.AcquireLifetimeOwner(ctx)
	if owner != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquisition = owner %v, err %v", owner, err)
	}
}

type existingControlFixture struct {
	parent   string
	store    *Store
	controls []*ControlDir
	owners   []*LifetimeOwnerLease
}

func newExistingControlFixture(t *testing.T) *existingControlFixture {
	t.Helper()
	parent, err := os.MkdirTemp("", "existing-control-")
	testassert.Must(t, err)
	fixture := &existingControlFixture{parent: parent}
	t.Cleanup(func() {
		var closeErr error
		for index := len(fixture.owners) - 1; index >= 0; index-- {
			closeErr = errors.Join(closeErr, fixture.owners[index].Release())
		}
		for index := len(fixture.controls) - 1; index >= 0; index-- {
			closeErr = errors.Join(closeErr, fixture.controls[index].Close())
		}
		if fixture.store != nil {
			closeErr = errors.Join(closeErr, fixture.store.Close())
		}
		if closeErr != nil {
			t.Errorf("retain existing-control fixture %s: %v", fixture.parent, closeErr)
			return
		}
		testassert.Must(t, os.RemoveAll(fixture.parent))
	})
	fixture.store, err = InitStore(filepath.Join(parent, "state"))
	testassert.Must(t, err)
	return fixture
}

func (f *existingControlFixture) control(t *testing.T) *ControlDir {
	t.Helper()
	control, err := f.store.OpenInspectionContext(t.Context(), strings.Repeat("a", 32), true)
	if control != nil {
		f.controls = append(f.controls, control)
	}
	testassert.Must(t, err)
	return control
}

func (f *existingControlFixture) own(lease *LifetimeOwnerLease) {
	if lease != nil {
		f.owners = append(f.owners, lease)
	}
}

func TestControlExistingLifetimeAbsentCreatesNothing(t *testing.T) {
	fixture := newExistingControlFixture(t)
	control := fixture.control(t)
	testassert.Must(t, os.WriteFile(filepath.Join(control.dir, "sentinel.json"), []byte("unchanged bytes"), 0o600))
	before := treefixture.Snapshot(t, fixture.store.Root)
	lease, present, err := control.TryAcquireExistingLifetimeOwnerContext(t.Context())
	fixture.own(lease)
	if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("existing-only observer changed tree bytes or mode")
	}
	if err != nil || present || lease != nil {
		t.Fatalf("whole absent owner: present=%t error=%v", present, err)
	}
	requireMaintenanceReleased(t, fixture.store)
}

func TestControlExistingLifetimeAcquiresExistingAndReportsBusy(t *testing.T) {
	fixture := newExistingControlFixture(t)
	first, second := fixture.control(t), fixture.control(t)
	initial, err := first.AcquireLifetimeOwner(t.Context())
	fixture.own(initial)
	testassert.Must(t, err)
	before := treefixture.Snapshot(t, fixture.store.Root)
	busyCtx, cancelBusy := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelBusy()
	busy, present, err := second.TryAcquireExistingLifetimeOwnerContext(busyCtx)
	fixture.own(busy)
	if !present || !errors.Is(err, task.ErrLockBusy) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("existing busy owner: present=%t error=%v", present, err)
	}
	testassert.Must(t, initial.Release())
	lease, present, err := second.TryAcquireExistingLifetimeOwnerContext(t.Context())
	fixture.own(lease)
	if err != nil || !present || lease == nil {
		t.Fatalf("existing acquired owner: present=%t error=%v", present, err)
	}
	if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("existing acquisition changed tree bytes or mode")
	}
	if err = fixture.store.Close(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("existing lease lost maintenance protection: %v", err)
	}
	testassert.Must(t, lease.Release())
	testassert.Must(t, lease.Release())
	requireMaintenanceReleased(t, fixture.store)
}

func TestControlExistingLifetimeCancellationAndClosedRefuseWithoutWrites(t *testing.T) {
	fixture := newExistingControlFixture(t)
	control := fixture.control(t)
	before := treefixture.Snapshot(t, fixture.store.Root)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	lease, present, err := control.TryAcquireExistingLifetimeOwnerContext(ctx)
	fixture.own(lease)
	if !errors.Is(err, context.Canceled) || present {
		t.Fatalf("canceled observer: %v", err)
	}
	testassert.Must(t, control.Close())
	lease, present, err = control.TryAcquireExistingLifetimeOwnerContext(t.Context())
	fixture.own(lease)
	if !errors.Is(err, os.ErrClosed) || present {
		t.Fatalf("closed observer: %v", err)
	}
	if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("refused observation changed storage")
	}
}

func TestControlExistingLifetimeRefusesUnsafeInodes(t *testing.T) {
	for _, kind := range []string{"mode", "symlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			fixture := newExistingControlFixture(t)
			control := fixture.control(t)
			path := filepath.Join(control.dir, controlLifetimeOwnerLockName)
			switch kind {
			case "mode":
				testassert.Must(t, os.WriteFile(path, nil, 0o600))
				testassert.Must(t, os.Chmod(path, 0o644))
			case "symlink":
				testassert.Must(t, os.WriteFile(path+"-target", []byte("preserve"), 0o600))
				testassert.Must(t, os.Symlink(filepath.Base(path)+"-target", path))
			case "directory":
				testassert.Must(t, os.Mkdir(path, 0o700))
			}
			before := treefixture.Snapshot(t, fixture.store.Root)
			lease, _, err := control.TryAcquireExistingLifetimeOwnerContext(t.Context())
			fixture.own(lease)
			if err == nil || task.RecordAbsent(err) {
				t.Fatalf("unsafe %s became free/absent: %v", kind, err)
			}
			if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("unsafe observer modified storage")
			}
			requireMaintenanceReleased(t, fixture.store)
		})
	}
}

type existingControlFault struct {
	faultfixture.BaseFaultInjector
	acquire error
	cancel  context.CancelFunc
	unlocks int
	fault   error
}

func (*existingControlFault) OnLockFileBarrier(string) error      { return nil }
func (*existingControlFault) OnLockParentDirBarrier(string) error { return nil }

// OnFlock is the sync point of an existing-lock open, which issues no barrier.
func (f *existingControlFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == controlLifetimeOwnerLockName && operation&unix.LOCK_EX != 0 {
		if f.cancel != nil {
			f.cancel()
		}
		return f.acquire
	}
	if filepath.Base(path) == ".maintenance.lock" && operation == unix.LOCK_UN && f.unlocks > 0 {
		f.unlocks--
		return f.fault
	}
	return nil
}

func TestControlExistingLifetimeJoinedAbsenceFaultRetainsCleanup(t *testing.T) {
	fixture := newExistingControlFixture(t)
	control := fixture.control(t)
	fault := &existingControlFault{unlocks: 1, fault: errors.New("maintenance release fault")}
	fixture.store.SetFaultInjector(fault)
	defer func() { fault.unlocks = 0 }()
	lease, present, err := control.TryAcquireExistingLifetimeOwnerContext(t.Context())
	fixture.own(lease)
	if lease == nil || present || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, fault.fault) || task.RecordAbsent(err) {
		t.Fatalf("joined absence lost cleanup/fault: present=%t error=%v", present, err)
	}
	testassert.Must(t, lease.Release())
	requireMaintenanceReleased(t, fixture.store)
}

func TestControlExistingLifetimeAcquisitionFaultAndCancellationStayFaults(t *testing.T) {
	for _, kind := range []string{"joined-acquisition", "cancel"} {
		t.Run(kind, func(t *testing.T) { checkExistingControlOpenFault(t, kind) })
	}
}

func checkExistingControlOpenFault(t *testing.T, kind string) {
	t.Helper()
	fixture := newExistingControlFixture(t)
	control := fixture.control(t)
	initial, err := control.AcquireLifetimeOwner(t.Context())
	fixture.own(initial)
	testassert.Must(t, err)
	testassert.Must(t, initial.Release())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := &existingControlFault{fault: errors.New("existing barrier fault")}
	if kind == "joined-acquisition" {
		fault.acquire = errors.Join(os.ErrNotExist, fault.fault)
	} else {
		fault.cancel = cancel
	}
	fixture.store.SetFaultInjector(fault)
	before := treefixture.Snapshot(t, fixture.store.Root)
	lease, present, err := control.TryAcquireExistingLifetimeOwnerContext(ctx)
	fixture.own(lease)
	if err == nil || task.RecordAbsent(err) {
		t.Fatalf("observation fault became absence: %v", err)
	}
	if kind == "joined-acquisition" && !errors.Is(err, fault.fault) {
		t.Fatalf("acquisition cause lost: %v", err)
	}
	if kind == "cancel" && (!present || !errors.Is(err, context.Canceled)) {
		t.Fatalf("mid-acquisition cancellation lost: %v", err)
	}
	if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("failed existing observer modified bytes/mode")
	}
	requireMaintenanceReleased(t, fixture.store)
}
