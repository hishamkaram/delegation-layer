package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func operatorDispositionFixture(t *testing.T) (*Store, *TaskDir, taskdisposition.OperatorDispositionQueue) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	receipt := submitfixture.Receipt(t, td)
	boot, err := bootid.Current()
	testassert.Must(t, err)
	self, err := processwatch.ObserveProcess(os.Getpid())
	testassert.Must(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	deadline := time.Now().UTC().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "settlement-plan", BootID: boot, Deadline: deadline})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "settlement-scope", BootID: boot, Deadline: deadline})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 1<<30 + 1, ProcessStart: self.StartToken(), PGID: 1<<30 + 1})
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	return store, td, taskdisposition.OperatorDispositionQueue{NumericTaskID: receipt.NumericTaskID, Label: receipt.Label, Ended: true}
}

func TestOperatorDispositionImmutableRetryAndNativeClaimsRemainUnknown(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	before, err := os.ReadDir(td.Dir)
	testassert.Must(t, err)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	after, err := os.ReadDir(td.Dir)
	testassert.Must(t, err)
	if len(before) != len(after) {
		t.Fatal("prepare changed task entries")
	}
	winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	encoded, err := os.ReadFile(filepath.Join(td.Dir, operatorDispositionName))
	testassert.Must(t, err)
	again, err := td.ConfirmOperatorDispositionContext(t.Context(), taskdisposition.OperatorDispositionQueue{}, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if !reflect.DeepEqual(winner, again) {
		t.Fatal("retry changed immutable winner")
	}
	for range 2 {
		allowed, readErr := td.ReadSupervisorMaintenancePermissionContext(t.Context(), queue, processwatch.NativeObservation{})
		testassert.Must(t, readErr)
		if !allowed {
			t.Fatal("immutable permission disappeared between maintenance assessments")
		}
	}
	current, err := os.ReadFile(filepath.Join(td.Dir, operatorDispositionName))
	testassert.Must(t, err)
	if !bytes.Equal(encoded, current) {
		t.Fatal("maintenance rewrote disposition")
	}
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	testassert.Must(t, err)
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	testassert.Must(t, err)
	if closure.Closed() || evidence.Termination != nil || evidence.WorkerWait != nil {
		t.Fatal("administrative permission fabricated native closure")
	}
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof != nil {
		t.Fatal("administrative permission released generic claims")
	}
	for _, name := range []string{"outcome.json", "provider.exit", "lifetime/terminated.json", "lifetime/worker-wait.json"} {
		if _, err = os.Stat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fabricated %s: %v", name, err)
		}
	}
}

func TestOperatorDispositionRefusesExactQueueFaultsAndStaleChallenge(t *testing.T) {
	_, td, queue := operatorDispositionFixture(t)
	for _, bad := range []taskdisposition.OperatorDispositionQueue{{}, {NumericTaskID: queue.NumericTaskID + 1, Label: queue.Label, Ended: true}, {NumericTaskID: queue.NumericTaskID, Label: queue.Label + "x", Ended: true}} {
		if _, _, err := td.PrepareOperatorDispositionContext(t.Context(), bad, processwatch.NativeObservation{}); err == nil {
			t.Fatal("accepted unknown or mismatched queue")
		}
	}
	_, _, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if _, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, strings.Repeat("a", 64), processwatch.NativeObservation{}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("stale challenge: %v", err)
	}
	if _, err = os.Stat(filepath.Join(td.Dir, operatorDispositionName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale challenge persisted permission")
	}
}

func TestOperatorDispositionRefusesLiveAndUnknownNativeIdentities(t *testing.T) {
	for _, kind := range []string{"worker", "launch", "unknown-worker", "unknown-launch", "unknown-boot"} {
		t.Run(kind, func(t *testing.T) {
			store, td, queue := operatorDispositionFixture(t)
			mutateDispositionNativeFixture(t, td, kind)
			if _, _, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{}); err == nil {
				t.Fatal("unproven native identity authorized settlement")
			}
			if _, err := store.TaskEntryExists(td.TaskID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOperatorDispositionPrepareNeverCreatesMissingLocks(t *testing.T) {
	for _, name := range []string{".admission.lock", ".run.lock", "lifetime/owner.lock"} {
		t.Run(name, func(t *testing.T) {
			store, td, queue := operatorDispositionFixture(t)
			testassert.Must(t, td.Close())
			testassert.Must(t, os.Remove(filepath.Join(td.Dir, name)))
			metadata, err := OpenExistingStoreMetadataContext(t.Context(), store.Root, store.predicates)
			testassert.Must(t, err)
			defer storefixture.Close(t, metadata)
			opened, err := metadata.OpenTask(td.TaskID)
			if err == nil {
				_, _, err = opened.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
				testassert.Must(t, opened.Close())
			}
			if err == nil {
				t.Fatal("missing lock accepted")
			}
			if _, err = os.Stat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing lock created: %v", err)
			}
		})
	}
}

func TestOperatorDispositionRetainsBusyOwner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	other, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	_, _, err = other.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("active lifetime owner: %v", err)
	}
	testassert.Must(t, owner.Release())
}

func TestOperatorDispositionAmbiguousWritePreservesWinnerAndError(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	fault := errors.New("lost disposition acknowledgement")
	hook := &prooffixture.AfterLink{Target: filepath.Join(td.Dir, operatorDispositionName), Injected: fault}
	store.SetFaultInjector(hook)
	winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	store.SetFaultInjector(nil)
	if winner == nil || !errors.Is(err, fault) || !hook.Fired {
		t.Fatalf("lost ack winner=%+v error=%v", winner, err)
	}
	again, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if !reflect.DeepEqual(winner, again) {
		t.Fatal("lost ack retry changed winner")
	}
}

func TestOperatorDispositionConcurrentConfirmsKeepOneWinner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			opened, openErr := OpenExistingStoreMetadataContext(t.Context(), store.Root, store.predicates)
			if openErr != nil {
				outcomes <- openErr
				return
			}
			current, openErr := opened.OpenTask(td.TaskID)
			if openErr != nil {
				outcomes <- errors.Join(openErr, opened.Close())
				return
			}
			_, confirmErr := current.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
			outcomes <- errors.Join(confirmErr, current.Close(), opened.Close())
		})
	}
	wg.Wait()
	close(outcomes)
	for err := range outcomes {
		if err != nil && !errors.Is(err, task.ErrLockBusy) {
			t.Fatal(err)
		}
	}
	winner, err := td.ConfirmOperatorDispositionContext(context.Background(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if winner.Challenge != challenge {
		t.Fatal("concurrent confirmations changed challenge")
	}
}

func TestOperatorDispositionRejectsRootSubstitutionAndAdvancedLaunchSet(t *testing.T) {
	for _, mode := range []string{"root", "launch"} {
		t.Run(mode, func(t *testing.T) {
			store, td, queue := operatorDispositionFixture(t)
			_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
			testassert.Must(t, err)
			if mode == "root" {
				testassert.Must(t, os.Rename(store.Root, store.Root+".original"))
				replacement, initErr := InitStore(store.Root)
				testassert.Must(t, initErr)
				t.Cleanup(func() { testassert.Must(t, replacement.Close()) })
			} else {
				self, observeErr := processwatch.ObserveProcess(os.Getpid())
				testassert.Must(t, observeErr)
				owner, ownerErr := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
				testassert.Must(t, ownerErr)
				_, err = td.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 2, PID: 1<<30 + 2, ProcessStart: self.StartToken(), PGID: 1<<30 + 2})
				testassert.Must(t, err)
				testassert.Must(t, owner.Release())
			}
			if _, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("changed %s subject accepted: %v", mode, err)
			}
		})
	}
}

type dispositionWriteFault struct {
	faultfixture.BaseFaultInjector
	target, mode string
	cause        error
	fired        bool
}

func (f *dispositionWriteFault) OnStageWrite(_ string, data []byte) (int, error) {
	if f.mode == "absent" && !f.fired {
		f.fired = true
		return 0, f.cause
	}
	return len(data), nil
}

func (f *dispositionWriteFault) OnAfterLinkDirBarrier(path string) error {
	if path != f.target || f.fired {
		return nil
	}
	f.fired = true
	if f.mode == "unreadable" {
		return errors.Join(f.cause, os.WriteFile(path, []byte("{broken"), 0o600))
	}
	if f.mode == "conflicting" {
		data, err := os.ReadFile(path)
		if err != nil {
			return errors.Join(f.cause, err)
		}
		var record taskdisposition.OperatorDispositionRecord
		if err = controlrecord.DecodeStrict(data, &record); err != nil {
			return errors.Join(f.cause, err)
		}
		record.ConfirmedAt = "2026-11-15T00:00:00Z"
		data, err = controlrecord.MarshalCanonical(record)
		if err != nil {
			return errors.Join(f.cause, err)
		}
		return errors.Join(f.cause, os.WriteFile(path, data, 0o600))
	}
	return f.cause
}

func TestOperatorDispositionAmbiguousAbsentConflictingAndUnreadable(t *testing.T) {
	for _, mode := range []string{"absent", "conflicting", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			store, td, queue := operatorDispositionFixture(t)
			_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
			testassert.Must(t, err)
			injected := errors.New("ambiguous disposition write")
			hook := &dispositionWriteFault{target: filepath.Join(td.Dir, operatorDispositionName), mode: mode, cause: injected}
			store.SetFaultInjector(hook)
			winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
			store.SetFaultInjector(nil)
			if !hook.fired || !errors.Is(err, injected) {
				t.Fatalf("write cause disappeared: winner=%+v err=%v", winner, err)
			}
			if mode == "absent" && winner == nil {
				t.Fatal("authoritative absence did not replay the original candidate")
			}
			if mode == "conflicting" && (winner == nil || !errors.Is(err, task.ErrInvariantFault)) {
				t.Fatalf("conflicting winner not preserved: %+v %v", winner, err)
			}
			if mode == "unreadable" && winner != nil {
				t.Fatal("unreadable winner was replaced")
			}
		})
	}
}

type dispositionBootObservation struct {
	processwatch.NativeObservation
	boot string
}

func (n dispositionBootObservation) CurrentBootID() (string, error) { return n.boot, nil }

func TestOperatorDispositionRefusesUnknownOrPreviousBootAndAllActiveOwners(t *testing.T) {
	for _, boot := range []string{"unknown", "linux:00000000-0000-0000-0000-000000000001", "darwin:boot-session:00000000-0000-0000-0000-000000000001"} {
		t.Run(boot, func(t *testing.T) {
			_, td, queue := operatorDispositionFixture(t)
			if _, _, err := td.PrepareOperatorDispositionContext(t.Context(), queue, dispositionBootObservation{boot: boot}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("unknown/previous boot authorized settlement: %v", err)
			}
		})
	}
	for _, name := range []string{".admission.lock", ".run.lock", "lifetime/owner.lock"} {
		t.Run(name, func(t *testing.T) {
			store, td, queue := operatorDispositionFixture(t)
			held, err := store.openExistingLock(filepath.Join(td.Dir, name), filelease.LockLevelRun)
			testassert.Must(t, err)
			testassert.Must(t, held.LockEX(t.Context()))
			t.Cleanup(func() { testassert.Must(t, held.Close()) })
			other, err := store.OpenTask(td.TaskID)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, other.Close()) })
			_, _, err = other.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
			testassert.Must(t, held.Unlock())
			if !errors.Is(err, task.ErrLockBusy) {
				t.Fatalf("active %s authorized settlement: %v", name, err)
			}
		})
	}
}

func mutateDispositionNativeFixture(t *testing.T, td *TaskDir, kind string) {
	t.Helper()
	self, err := processwatch.ObserveProcess(os.Getpid())
	testassert.Must(t, err)
	if strings.Contains(kind, "launch") {
		records, readErr := td.ReadLifetimeLaunchesContext(t.Context())
		testassert.Must(t, readErr)
		record := records[0]
		if kind == "launch" {
			record.PID = os.Getpid()
			record.ProcessStart = self.StartToken()
		} else {
			record.ProcessStart = "unknown"
		}
		data, encodeErr := controlrecord.MarshalCanonical(record)
		testassert.Must(t, encodeErr)
		testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(1)), data, 0o600))
	} else if kind == "unknown-boot" {
		registration, readErr := td.ReadLifetimeRegistrationContext(t.Context())
		testassert.Must(t, readErr)
		registration.BootID = "unknown"
		data, encodeErr := controlrecord.MarshalCanonical(registration)
		testassert.Must(t, encodeErr)
		testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName), data, 0o600))
	} else {
		record, readErr := td.ReadLifetimeWorkerContext(t.Context())
		testassert.Must(t, readErr)
		if kind == "worker" {
			record.PID = os.Getpid()
			record.ProcessStart = self.StartToken()
		} else {
			record.ProcessStart = "unknown"
		}
		data, encodeErr := controlrecord.MarshalCanonical(record)
		testassert.Must(t, encodeErr)
		testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName), data, 0o600))
	}
}

type dispositionCancelAfterCommit struct {
	faultfixture.BaseFaultInjector
	target string
	cancel context.CancelFunc
}

func (f dispositionCancelAfterCommit) OnAfterLinkDirBarrier(path string) error {
	if path == f.target {
		f.cancel()
	}
	return nil
}

func TestOperatorDispositionCancellationAfterCommitKeepsImmutableWinner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store.SetFaultInjector(&dispositionCancelAfterCommit{target: filepath.Join(td.Dir, operatorDispositionName), cancel: cancel})
	_, err = td.ConfirmOperatorDispositionContext(ctx, queue, challenge, processwatch.NativeObservation{})
	store.SetFaultInjector(nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("commit cancellation was lost: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(td.Dir, operatorDispositionName))
	testassert.Must(t, err)
	winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	after, err := os.ReadFile(filepath.Join(td.Dir, operatorDispositionName))
	testassert.Must(t, err)
	if winner.Challenge != challenge || !bytes.Equal(before, after) {
		t.Fatal("cancelled acknowledgement rewrote durable winner")
	}
}

// Regression: an observation that ended while rebuilding a valid
// disposition's subject was reported as an evidence fault on the task.
func TestOperatorDispositionReadKeepsInterruption(t *testing.T) {
	_, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{Caller: ".(*TaskDir).operatorDispositionSubjectWithPinContext"})
	_, err = td.ReadOperatorDispositionContext(ctx)
	if !ctx.Fired() {
		t.Fatal("observation never reached disposition subject reconstruction")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended disposition read = %v, want pure interruption", err)
	}
}

// A matching operator disposition whose publication proof failed is not
// confirmed; a retry repeats the proof before confirming it.
func TestOperatorDispositionReturnsNoUnprovenMatchingWinner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	store.SetFaultInjector(prooffixture.Fail([]string{filepath.Join(td.Dir, operatorDispositionName)}, nil))
	for attempt := range 2 {
		winner, confirmErr := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
		if winner != nil || !errors.Is(confirmErr, prooferr.ErrUncertainDurability) {
			t.Fatalf("attempt %d over a failing publication proof = %+v, %v", attempt, winner, confirmErr)
		}
	}
	store.SetFaultInjector(nil)
	winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if winner == nil || winner.Challenge != challenge {
		t.Fatalf("proven disposition = %+v", winner)
	}
}

// Settlement names the supervisor receipt it read, so the task directory
// holding it is proven before the disposition commits.
func TestOperatorDispositionProvesItsReceiptBeforeCommitting(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	store.SetFaultInjector(prooffixture.Fail(nil, []string{td.Dir}))
	winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	store.SetFaultInjector(nil)
	if winner != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("confirmation over an unproven receipt = %+v, %v", winner, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, operatorDispositionName))
	winner, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if winner == nil {
		t.Fatal("confirmation after the proof succeeded returned no disposition")
	}
}

// Replaying an existing disposition proves the lifetime records it names
// before confirming it again.
func TestOperatorDispositionReplayProvesItsLifetimeRecords(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	first, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	store.SetFaultInjector(prooffixture.Fail(nil, []string{filepath.Join(td.Dir, lifetimepath.Directory)}))
	replay, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	store.SetFaultInjector(nil)
	if replay != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("replay over unproven lifetime records = %+v, %v", replay, err)
	}
	replay, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if *replay != *first {
		t.Fatalf("proven replay = %+v, want %+v", replay, first)
	}
}

// conflictingDispositionFault links a different disposition for the same
// challenge just before the candidate is staged, then fails the barrier
// that would prove that conflicting winner.
type conflictingDispositionFault struct {
	faultfixture.BaseFaultInjector
	td        *TaskDir
	challenge string
	failed    bool
	planted   bool
	err       error
}

func (f *conflictingDispositionFault) OnBeforeStageCreate(_, destination string) error {
	if destination != filepath.Join(f.td.Dir, operatorDispositionName) || f.planted {
		return nil
	}
	f.planted = true
	subject, err := f.td.operatorDispositionSubjectContext(context.Background())
	if err != nil {
		f.err = err
		return err
	}
	rival := taskdisposition.OperatorDispositionRecord{SchemaVersion: task.SchemaVersion, Subject: subject, Challenge: f.challenge, ConfirmedAt: time.Unix(1, 0).UTC().Format(time.RFC3339Nano)}
	data, err := recordcodec.MarshalControl(rival)
	if err != nil {
		f.err = err
		return err
	}
	f.err = os.WriteFile(destination, data, 0o600)
	return f.err
}

func (f *conflictingDispositionFault) OnPostLinkDirBarrier(path string) error {
	if path == filepath.Join(f.td.Dir, operatorDispositionName) {
		f.failed = true
		return errors.New("injected conflicting winner barrier fault")
	}
	return nil
}

// A conflicting disposition winner is reported only once proven durable.
func TestOperatorDispositionReturnsNoUnprovenConflictingWinner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	fault := &conflictingDispositionFault{td: td, challenge: challenge}
	store.SetFaultInjector(fault)
	winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	store.SetFaultInjector(nil)
	testassert.Must(t, fault.err)
	if winner != nil || !fault.planted || !fault.failed || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("conflicting winner over a failed proof = %+v, %v (barrier failed=%t)", winner, err, fault.failed)
	}
}

func TestStaleDispositionChallengeProvesBothSubjectDirectories(t *testing.T) {
	_, td, queue := operatorDispositionFixture(t)
	stale := taskdigest.ComputeSHA256([]byte("stale challenge"))
	checkStopProofPath(t, td, []string{filepath.Join(td.Dir, lifetimepath.Directory), td.Dir}, taskfault.ErrIdentityMismatch, func() error {
		winner, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, stale, processwatch.NativeObservation{})
		if winner != nil {
			t.Fatal("confirmed a stale challenge")
		}
		return err
	})
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, operatorDispositionName))
}

// An existing winner decides a conflicting retry just as it does a match.
func TestDispositionConflictProvesTheExistingWinner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	other := taskdigest.ComputeSHA256([]byte("different challenge"))
	confirm := func() error {
		winner, confirmErr := td.ConfirmOperatorDispositionContext(t.Context(), queue, other, processwatch.NativeObservation{})
		if winner != nil {
			t.Fatal("confirmed an unrelated challenge")
		}
		return confirmErr
	}
	store.SetFaultInjector(prooffixture.FailWinner(operatorDispositionName))
	err = confirm()
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("unproven disposition conflict: %v", err)
	}
	if err = confirm(); !errors.Is(err, task.ErrInvariantFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven disposition conflict: %v", err)
	}
}

// Canonical closure can also appear after a challenge was prepared.
func TestDispositionConfirmationProvesLateClosure(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	native := processwatch.NativeObservation{}
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, native)
	testassert.Must(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	worker, err := td.ReadLifetimeWorkerContext(t.Context())
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(worker)
	testassert.Must(t, err)
	code := 0
	_, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &code,
	})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	store.SetFaultInjector(probe)
	_, next, err := td.PrepareOperatorDispositionContext(t.Context(), queue, native)
	store.SetFaultInjector(nil)
	if next != "" || !errors.Is(err, task.ErrTerminalTask) || len(probe.Dirs) != 0 {
		t.Fatalf("passive challenge = %q, %v, proofs=%v", next, err, probe.Dirs)
	}
	checkStopRefusal(t, td, filepath.Join(td.Dir, lifetimepath.Directory), task.ErrTerminalTask, func() error {
		winner, confirmErr := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, native)
		if winner != nil {
			t.Errorf("confirmed despite canonical closure: %+v", winner)
		}
		return confirmErr
	})
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, operatorDispositionName))
}

// A publication can win after preparation. Confirm must prove what
// disqualifies the challenge, even though no disposition will be written.
func TestDispositionConfirmationProvesLatePublication(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	executionfixture.Seal(t, td)
	executionfixture.Collect(t, td.Collect)
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	store.SetFaultInjector(probe)
	_, next, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	store.SetFaultInjector(nil)
	if next != "" || !errors.Is(err, task.ErrTerminalTask) || len(probe.Dirs) != 0 {
		t.Fatalf("passive challenge = %q, %v, proofs=%v", next, err, probe.Dirs)
	}
	checkStopRefusal(t, td, td.Dir, task.ErrTerminalTask, func() error {
		winner, confirmErr := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
		if winner != nil {
			t.Errorf("confirmed despite late publication: %+v", winner)
		}
		return confirmErr
	})
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, operatorDispositionName))
}

// A retried confirmation that finds its own winner must repeat the winner's
// directory barrier before confirming it: an earlier publication can have
// failed after the link (#251 family).
func TestOperatorDispositionRetryAcknowledgesExistingWinner(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)

	store.SetFaultInjector(prooffixture.FailWinner(operatorDispositionName))
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	again, err := td.ConfirmOperatorDispositionContext(t.Context(), taskdisposition.OperatorDispositionQueue{}, challenge, processwatch.NativeObservation{})
	if again != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("retry over an unacknowledged winner = %+v, %v; want uncertain durability", again, err)
	}
}

// A settlement names its lifetime records by digest and can never be replaced,
// so it commits only after those records are proven durable.
func TestOperatorDispositionProvesTheLifetimeItNames(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)

	fault := prooffixture.FailRecords(filepath.Join(td.Dir, lifetimepath.Directory))
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	record, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	if record != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("settlement over unproven lifetime records = %+v, %v; want uncertain durability", record, err)
	}
	store.SetFaultInjector(nil)
	if _, err = td.ReadOperatorDispositionContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("disposition after the refused settlement = %v; want none", err)
	}
	if _, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{}); err != nil {
		t.Fatalf("settlement retry after the proof succeeds = %v", err)
	}
}

// A maintenance assessment reads the settlement without a barrier; the
// maintenance that changes the supervisor on it proves the settlement first.
func TestMaintenancePermissionIsProvenOnlyForACallerThatActs(t *testing.T) {
	store, td, queue := operatorDispositionFixture(t)
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)

	fault := prooffixture.FailRecords(td.Dir)
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	allowed, err := td.ReadSupervisorMaintenancePermissionContext(t.Context(), queue, processwatch.NativeObservation{})
	if err != nil || !allowed || fault.Proofs() != 0 {
		t.Fatalf("assessed permission = %v, %v with %d proofs; want it granted with no proof", allowed, err, fault.Proofs())
	}
	allowed, err = td.ProveSupervisorMaintenancePermissionContext(t.Context(), queue, processwatch.NativeObservation{})
	if allowed || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("permission over an unproven settlement = %v, %v; want uncertain durability", allowed, err)
	}
	// The settlement was checked against the lifetime records, so they are
	// part of the same proof.
	store.SetFaultInjector(prooffixture.FailRecords(filepath.Join(td.Dir, lifetimepath.Directory)))
	allowed, err = td.ProveSupervisorMaintenancePermissionContext(t.Context(), queue, processwatch.NativeObservation{})
	if allowed || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("permission over unproven lifetime records = %v, %v; want uncertain durability", allowed, err)
	}
	store.SetFaultInjector(nil)
	if allowed, err = td.ProveSupervisorMaintenancePermissionContext(t.Context(), queue, processwatch.NativeObservation{}); err != nil || !allowed {
		t.Fatalf("permission after the proof succeeds = %v, %v; want it granted", allowed, err)
	}
}
