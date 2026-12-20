package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// A durable Wait winner that differs from the candidate is returned with the
// typed conflict only after its own barrier succeeds; until then the result is
// retryable and carries no winner (#253).
func TestTaskWorkerWaitConflictRequiresDurableWinner(t *testing.T) {
	workerStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
	first, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     new(0),
	})
	testassert.Must(t, err)
	conflicting := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitExitError,
		ExitCode:     new(-1),
	}

	td.store.SetFaultInjector(prooffixture.FailWinner(lifetimepath.WorkerWaitName))
	winner, err := td.RecordLifetimeWorkerWait(conflicting)
	td.store.SetFaultInjector(nil)
	// The comparison is no identity failure: the guardian retries an
	// uncertain proof but not a mismatch.
	if winner != nil || errors.Is(err, task.ErrLifetimeRecordConflict) || errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("conflict over an unacknowledged winner = %+v, %v; want a retryable failure without a winner or mismatch", winner, err)
	}

	winner, err = td.RecordLifetimeWorkerWait(conflicting)
	if !errors.Is(err, task.ErrLifetimeRecordConflict) || !reflect.DeepEqual(winner, first) {
		t.Fatalf("conflict over a durable winner = %+v, %v; want the unchanged winner", winner, err)
	}
}

// Install a real competing Wait between the absence check and the link.
// Fail the loser's directory barrier once, so an immediate second proof
// would mask the failed attempt.
type waitCollisionFault struct {
	faultfixture.BaseFaultInjector
	dest    string
	failure error
	hit     bool
}

func (f *waitCollisionFault) OnLink(_, dest string) error {
	if dest != f.dest {
		return nil
	}
	return os.Rename(f.dest+".competing", dest)
}

func (f *waitCollisionFault) OnCleanupDirBarrier(dir string) error {
	if dir == filepath.Dir(f.dest) && !f.hit {
		f.hit = true
		return f.failure
	}
	return nil
}

func TestWaitCollisionStopsAtFailedCleanupProof(t *testing.T) {
	for _, kind := range []string{"task", "control"} {
		t.Run(kind, func(t *testing.T) {
			var store *Store
			var dest string
			var record func(context.Context, lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
			var first *lifetimerecord.LifetimeWorkerWaitRecord
			if kind == "control" {
				s, l, _, _, initial := waitedControlLifetime(t)
				store, dest, record, first = s, filepath.Join(l.control.dir, controlpath.WorkerWaitName), l.RecordLifetimeWorkerWaitContext, initial
			} else {
				workerStore := storefixture.Open(t, InitStore)
				td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
				worker, digest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
				store, dest, record = td.store, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName), td.RecordLifetimeWorkerWaitContext
				var err error
				first, err = record(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
					WorkerSHA256: digest, ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: new(0),
				})
				testassert.Must(t, err)
			}
			testassert.Must(t, os.Rename(dest, dest+".competing"))
			fault := &waitCollisionFault{dest: dest, failure: errors.New("failed competing wait barrier")}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			candidate := lifetimefacts.LifetimeWorkerWaitFacts{
				WorkerSHA256: first.WorkerSHA256, ChildPID: first.ChildPID, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: new(-1),
			}
			winner, err := record(t.Context(), candidate)
			if !fault.hit || !errors.Is(err, fault.failure) || !errors.Is(err, prooferr.ErrUncertainDurability) ||
				winner != nil || errors.Is(err, task.ErrLifetimeRecordConflict) || errors.Is(err, task.ErrInvariantFault) {
				t.Fatalf("failed winner proof returned %+v, %v", winner, err)
			}
			winner, err = record(t.Context(), candidate)
			if !reflect.DeepEqual(winner, first) || !errors.Is(err, task.ErrLifetimeRecordConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("repeated proof did not return durable conflict: %+v, %v", winner, err)
			}
		})
	}
}

// waitedControlLifetime returns a control lifetime whose worker's successful
// Wait is recorded, with that worker, its digest and the recorded winner.
func waitedControlLifetime(t *testing.T) (*Store, *ControlLifetime, *lifetimerecord.LifetimeWorkerRecord, string, *lifetimerecord.LifetimeWorkerWaitRecord) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	operationID := strings.Repeat("e", 32)
	control, err := store.OpenInspection(operationID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	deadline := time.Now().UTC().Add(time.Hour)
	lifetime, err := NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerInspection, taskdigest.ComputeSHA256([]byte("owner")), deadline)
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "conflict-plan", BootID: "conflict-boot", Deadline: deadline,
	})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "conflict-group", BootID: "conflict-boot", Deadline: deadline,
	})
	testassert.Must(t, err)
	worker, err := lifetime.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 2101, ProcessStart: "conflict-start", BootID: "conflict-boot"})
	testassert.Must(t, err)
	workerDigest := digestControlLifetimeRecord(t, worker)
	first, err := lifetime.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: controlLifetimeIntPointer(0),
	})
	testassert.Must(t, err)
	return store, lifetime, worker, workerDigest, first
}

// failControlProof fails every record-directory barrier of the store until
// the returned function clears it.
func failControlProof(t *testing.T, store *Store) (clear func()) {
	t.Helper()
	store.SetFaultInjector(prooffixture.Report("directory", "parent"))
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return func() { store.SetFaultInjector(nil) }
}

// The guardian stops retrying on a conflicting winner, so the winner is
// returned only once proven durable: a failed proof carries neither the
// winner nor the conflict, and a retry reports both.
func TestControlWorkerWaitConflictReturnsVerifiedWinner(t *testing.T) {
	store, lifetime, worker, workerDigest, first := waitedControlLifetime(t)
	conflicting := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: controlLifetimeIntPointer(-1),
	}

	clear := failControlProof(t, store)
	winner, err := lifetime.RecordLifetimeWorkerWaitContext(t.Context(), conflicting)
	clear()
	if winner != nil || errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("control conflict over an unproven winner = %+v, %v; want a retryable failure without a winner", winner, err)
	}

	winner, err = lifetime.RecordLifetimeWorkerWaitContext(t.Context(), conflicting)
	if !errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, task.ErrInvariantFault) || !reflect.DeepEqual(winner, first) {
		t.Fatalf("control conflict = %+v, %v; want the unchanged verified winner", winner, err)
	}
	// An invalid candidate is refused before any write and carries no winner.
	winner, err = lifetime.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: strings.Repeat("0", 64), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: controlLifetimeIntPointer(0),
	})
	if winner != nil || errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("invalid candidate = %+v, %v; want identity mismatch without a winner", winner, err)
	}
}

// A control journal refuses an unbound Wait over a cooperative scope that
// already holds a durable launch, as the task store does: the worker that
// never received its hello could not have launched a provider.
func TestControlUnboundWaitOverCooperativeLaunchIsRefused(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	operationID := strings.Repeat("f", 32)
	control, err := store.OpenInspection(operationID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	deadline := time.Now().UTC().Add(time.Hour)
	lifetime, err := NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerInspection, taskdigest.ComputeSHA256([]byte("owner")), deadline)
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "unbound-plan", BootID: "unbound-boot", Deadline: deadline,
	})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "unbound-group", BootID: "unbound-boot", Deadline: deadline,
	})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2201, ProcessStart: "unbound-launch", PGID: 2201})
	testassert.Must(t, err)
	wait, err := lifetime.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		ChildPID: 2200, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: controlLifetimeIntPointer(1),
	})
	if wait != nil || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("control unbound Wait over a launch = %+v, %v; want identity mismatch", wait, err)
	}
}

// errCountingContext counts Err calls and reports cancellation from call
// cancelAt on, so a test can end the context at one exact check.
type errCountingContext struct {
	context.Context
	calls    atomic.Int64
	cancelAt int64
}

func (c *errCountingContext) Err() error {
	if call := c.calls.Add(1); c.cancelAt > 0 && call >= c.cancelAt {
		return context.Canceled
	}
	return c.Context.Err()
}

// waitProofProbe records the context's Err count at the first proof of the
// Wait record and counts every such proof.
type waitProofProbe struct {
	faultfixture.BaseFaultInjector
	ctx     *errCountingContext
	atProof int64
	proofs  int
}

func (p *waitProofProbe) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) != lifetimepath.WorkerWaitName {
		return nil
	}
	if p.proofs == 0 {
		p.atProof = p.ctx.calls.Load()
	}
	p.proofs++
	return nil
}

// A context that ends after the differing winner was read and before it was
// proven returns no winner and no conflict: the guardian stops retrying on a
// conflict, so only a proven winner may carry one. A retry reports it. The
// candidate is recorded directly because the public entry derives its own
// persistence context.
func TestTaskWorkerWaitConflictEndedBeforeItsProofReturnsNoWinner(t *testing.T) {
	workerStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
	first, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: new(0),
	})
	testassert.Must(t, err)
	candidate := *first
	candidate.Result, candidate.ExitCode = lifetimerecord.LifetimeWorkerWaitExitError, new(-1)
	testassert.Must(t, lifetimerecord.ValidateLifetimeWorkerWaitRecord(&candidate))
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })

	// Calibrate: the last context check before the winner's first proof.
	calibration := &errCountingContext{Context: t.Context()}
	probe := &waitProofProbe{ctx: calibration}
	td.store.SetFaultInjector(probe)
	if _, err = td.recordLifetimeWorkerWaitCandidateContext(calibration, candidate); !errors.Is(err, task.ErrLifetimeRecordConflict) || probe.proofs == 0 || probe.atProof < 2 {
		t.Fatalf("calibration conflict = %v after %d proofs at check %d", err, probe.proofs, probe.atProof)
	}

	ended := &errCountingContext{Context: t.Context(), cancelAt: probe.atProof}
	probe = &waitProofProbe{ctx: ended}
	td.store.SetFaultInjector(probe)
	winner, err := td.recordLifetimeWorkerWaitCandidateContext(ended, candidate)
	td.store.SetFaultInjector(nil)
	if winner != nil || errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, context.Canceled) || probe.proofs != 0 {
		t.Fatalf("conflict ended before its proof = %+v, %v after %d proofs; want no winner, no conflict, cancellation", winner, err, probe.proofs)
	}

	winner, err = td.recordLifetimeWorkerWaitCandidateContext(t.Context(), candidate)
	if !errors.Is(err, task.ErrLifetimeRecordConflict) || !reflect.DeepEqual(winner, first) {
		t.Fatalf("retried conflict = %+v, %v; want the proven winner", winner, err)
	}
}

// A Wait that proves the worker absent refuses a new lifetime for good, so
// the refusal proves that Wait first.
func TestRecoveredAbsenceRefusalProvesItsWait(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	closeObservedLifetime(t, td)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	register := func() error {
		_, registerErr := td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "later-scope", BootID: "observed-boot", Deadline: time.Now().UTC().Add(time.Hour)})
		return registerErr
	}

	s.SetFaultInjector(prooffixture.FailRecords(filepath.Join(td.Dir, lifetimepath.Directory)))
	err = register()
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("registration over an unproven absence Wait = %v, want uncertain durability only", err)
	}
	if err = register(); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("registration after the proof succeeds = %v, want %v", err, task.ErrTerminalTask)
	}
}
