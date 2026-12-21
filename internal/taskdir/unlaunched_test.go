package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestControlLifetimeUnlaunchedDeadlineAndImmutableReplay(t *testing.T) {
	deadline := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)

	before := deadline.Add(-time.Nanosecond)
	if record, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return before }); record != nil || !errors.Is(err, lifetimerecord.ErrLifetimeDeadlineNotExpired) {
		t.Fatalf("seal before deadline = (%+v, %v), want nil/ErrLifetimeDeadlineNotExpired", record, err)
	}
	if _, err := lifetime.ReadLifetimeUnlaunchedContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fence after pre-deadline refusal = %v, want absence", err)
	}

	observed := deadline.Add(time.Second)
	first, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return observed })
	testassert.Must(t, err)
	if first == nil || first.ObservedAt != observed.Format(time.RFC3339Nano) {
		t.Fatalf("sealed record = %+v", first)
	}
	if validationErr := lifetimerecord.ValidateLifetimeUnlaunchedRecord(first); validationErr != nil {
		t.Fatalf("sealed record validation = %v", validationErr)
	}

	read, err := lifetime.ReadLifetimeUnlaunchedContext(t.Context())
	testassert.Must(t, err)
	if !reflect.DeepEqual(read, first) {
		t.Fatalf("read fence = %+v, want %+v", read, first)
	}
	// A reversed clock cannot reopen or rewrite a committed fence. Replay uses
	// the durable timestamp rather than refreshing it from the new observation.
	replay, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(-time.Hour) })
	testassert.Must(t, err)
	if !reflect.DeepEqual(replay, first) {
		t.Fatalf("replayed fence = %+v, want immutable winner %+v", replay, first)
	}
}

func TestControlLifetimeUnlaunchedRejectsNativeStateAndUnreadableFence(t *testing.T) {
	t.Run("intent", testControlLifetimeUnlaunchedRejectsIntent)
	t.Run("registration", testControlLifetimeUnlaunchedRejectsRegistration)
	t.Run("terminal", testControlLifetimeUnlaunchedRejectsTerminal)
	t.Run("unreadable", testControlLifetimeUnlaunchedRejectsUnreadable)
	t.Run("conflicting-native-record", testControlLifetimeUnlaunchedRejectsConflict)
}

func testControlLifetimeUnlaunchedRejectsIntent(t *testing.T) {
	t.Helper()
	deadline := time.Date(2026, time.February, 2, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	testassert.Must(t, recordWorkspaceLifetimeIntent(t, lifetime, deadline))
	if record, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) }); record != nil || !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("seal with intent = (%+v, %v), want nil/ErrAlreadyStarted", record, err)
	}
}

func testControlLifetimeUnlaunchedRejectsRegistration(t *testing.T) {
	t.Helper()
	deadline := time.Date(2026, time.February, 3, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	testassert.Must(t, recordWorkspaceLifetimeIntent(t, lifetime, deadline))
	_, err := lifetime.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "workspace-scope",
		BootID:    "workspace-boot",
		Deadline:  deadline,
	})
	testassert.Must(t, err)
	if record, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) }); record != nil || !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("seal with registration = (%+v, %v), want nil/ErrAlreadyStarted", record, err)
	}
}

func testControlLifetimeUnlaunchedRejectsTerminal(t *testing.T) {
	t.Helper()
	deadline := time.Date(2026, time.February, 4, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	testassert.Must(t, recordWorkspaceLifetimeIntent(t, lifetime, deadline))
	_, err := lifetime.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "workspace-scope",
		BootID:    "workspace-boot",
		Deadline:  deadline,
	})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	err = lifetime.WithLifetimeLaunchPermissionContext(t.Context(), func(*ControlTransaction) error { return nil })
	if !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("permission after termination = %v, want callback refusal", err)
	}
}

func testControlLifetimeUnlaunchedRejectsUnreadable(t *testing.T) {
	t.Helper()
	deadline := time.Date(2026, time.February, 5, 3, 4, 5, 0, time.UTC)
	_, control, lifetime := newWorkspaceControlLifetime(t, deadline)
	_, err := control.Put(controlpath.UnlaunchedName, controlfixture.Record{Request: "malformed-fence"})
	testassert.Must(t, err)
	if record, err := lifetime.ReadLifetimeUnlaunchedContext(t.Context()); record != nil || task.RecordAbsent(err) || err == nil {
		t.Fatalf("malformed fence = (%+v, %v), want strict non-absence error", record, err)
	}
	if record, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) }); record != nil || task.RecordAbsent(err) || err == nil {
		t.Fatalf("seal with malformed fence = (%+v, %v), want strict non-absence error", record, err)
	}
}

func testControlLifetimeUnlaunchedRejectsConflict(t *testing.T) {
	t.Helper()
	deadline := time.Date(2026, time.February, 6, 3, 4, 5, 0, time.UTC)
	_, control, lifetime := newWorkspaceControlLifetime(t, deadline)
	_, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
	testassert.Must(t, err)
	_, err = control.Put(controlpath.IntentName, lifetimerecord.LifetimeIntentRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        lifetime.identity.RootID,
		TaskID:        lifetime.identity.OperationID,
		OwnerKind:     lifetime.identity.OwnerKind,
		OwnerSHA256:   lifetime.identity.OwnerSHA256,
		ScopeKind:     lifetimerecord.LifetimeScopeProcessGroup,
		Assurance:     lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan:     "contradictory-plan",
		BootID:        "contradictory-boot",
		Deadline:      lifetime.identity.DeadlineText(),
		CreatedAt:     deadline.Add(time.Hour).Format(time.RFC3339Nano),
	})
	testassert.Must(t, err)
	if record, err := lifetime.ReadLifetimeUnlaunchedContext(t.Context()); record != nil || task.RecordAbsent(err) || err == nil {
		t.Fatalf("fence with contradictory intent = (%+v, %v), want strict non-absence error", record, err)
	}
}

func TestControlLifetimeUnlaunchedCommitFaultReplaysMatchingWinner(t *testing.T) {
	deadline := time.Date(2026, time.March, 2, 3, 4, 5, 0, time.UTC)
	store, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	injected := errors.New("injected post-link uncertainty")
	store.SetFaultInjector(&unlaunchedPostLinkFault{target: controlpath.UnlaunchedName, err: injected})
	observed := deadline.Add(time.Hour)
	uncertain, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return observed })
	if uncertain != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, injected) {
		t.Fatalf("uncertain seal = (%+v, %v), want no fence beside the uncertainty", uncertain, err)
	}
	store.SetFaultInjector(nil)

	read, err := lifetime.ReadLifetimeUnlaunchedContext(t.Context())
	testassert.Must(t, err)
	if read == nil || read.ObservedAt != observed.Format(time.RFC3339Nano) {
		t.Fatalf("winner after uncertain seal = %+v, want the committed candidate", read)
	}
	replay, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return observed.Add(time.Hour) })
	testassert.Must(t, err)
	if !reflect.DeepEqual(replay, read) {
		t.Fatalf("matching replay changed winner = %+v, want %+v", replay, read)
	}
}

func TestControlLifetimeUnlaunchedBusyOwnerAndPermissionCallback(t *testing.T) {
	deadline := time.Date(2026, time.April, 2, 3, 4, 5, 0, time.UTC)
	_, control, lifetime := newWorkspaceControlLifetime(t, deadline)
	owner, err := ownerlease.Acquire(t.Context(), t, control.AcquireLifetimeOwner)
	testassert.Must(t, err)
	record, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
	if record != nil || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("seal with active owner = (%+v, %v), want ErrLockBusy", record, err)
	}
	testassert.Must(t, owner.Release())

	_, err = lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
	testassert.Must(t, err)
	called := false
	err = lifetime.WithLifetimeLaunchPermissionContext(t.Context(), func(*ControlTransaction) error {
		called = true
		return nil
	})
	if !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) || called {
		t.Fatalf("callback after fence = %v, called=%t", err, called)
	}
}

func TestControlLifetimeUnlaunchedAndIntentRaceHaveOneWinner(t *testing.T) {
	deadline := time.Date(2026, time.May, 2, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	start := make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(2)
	var fence *lifetimerecord.LifetimeUnlaunchedRecord
	var fenceErr error
	var intent *lifetimerecord.LifetimeIntentRecord
	var intentErr error
	go func() {
		defer wait.Done()
		<-start
		fence, fenceErr = lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
	}()
	go func() {
		defer wait.Done()
		<-start
		intent, intentErr = lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
			ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
			Assurance: lifetimerecord.LifetimeAssuranceCooperative,
			ScopePlan: "workspace-plan",
			BootID:    "workspace-boot",
			Deadline:  deadline,
		})
	}()
	close(start)
	wait.Wait()

	if (fence == nil) == (intent == nil) {
		t.Fatalf("race winners fence=%+v err=%v intent=%+v err=%v; want exactly one durable winner", fence, fenceErr, intent, intentErr)
	}
	if fence != nil {
		if intentErr == nil || !errors.Is(intentErr, lifetimerecord.ErrLifetimeUnlaunched) {
			t.Fatalf("intent after fence = (%+v, %v), want ErrLifetimeUnlaunched", intent, intentErr)
		}
	} else if fenceErr == nil || !errors.Is(fenceErr, task.ErrAlreadyStarted) {
		t.Fatalf("fence after intent = (%+v, %v), want ErrAlreadyStarted", fence, fenceErr)
	}
}

func TestControlLifetimeRecordIntentRefusesFenceWithReversedClock(t *testing.T) {
	deadline := time.Date(2026, time.June, 2, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	_, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
	testassert.Must(t, err)
	intent, err := lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "reversed-clock-plan",
		BootID:    "reversed-clock-boot",
		Deadline:  deadline,
	})
	if intent != nil || !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("intent after reversed clock = (%+v, %v), want ErrLifetimeUnlaunched", intent, err)
	}
}

func newWorkspaceControlLifetime(t *testing.T, deadline time.Time) (*Store, *ControlDir, *ControlLifetime) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	operationID := strings.Repeat("f", 32)
	control, err := store.OpenWorkspaceOperation(t.Context(), operationID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	ownerSHA256 := taskdigest.ComputeSHA256([]byte("workspace-operation-owner"))
	lifetime, err := NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerWorkspace, ownerSHA256, deadline)
	testassert.Must(t, err)
	return store, control, lifetime
}

func recordWorkspaceLifetimeIntent(t *testing.T, lifetime *ControlLifetime, deadline time.Time) error {
	t.Helper()
	_, err := lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "workspace-plan",
		BootID:    "workspace-boot",
		Deadline:  deadline,
	})
	return err
}

type unlaunchedPostLinkFault struct {
	faultfixture.BaseFaultInjector
	target string
	err    error
}

func (f *unlaunchedPostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == f.target {
		return f.err
	}
	return nil
}

// Regression: an observation that ended during the fence's native-state
// inventory was reported as an evidence conflict on the operation.
func TestControlLifetimeUnlaunchedReadKeepsInterruption(t *testing.T) {
	deadline := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	_, _, lifetime := newWorkspaceControlLifetime(t, deadline)
	_, err := lifetime.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Second) })
	testassert.Must(t, err)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{Caller: ".ensureNoNativeLifetimeRecordsTx"})
	// The transaction derives its own context, whose checks do not reach the
	// fixture's Err; run the real fence read on a transaction bound to it.
	err = lifetime.control.WithLock(t.Context(), func(tx *ControlTransaction) error {
		tx.ctx = ctx
		_, readErr := readControlLifetimeUnlaunchedTx(tx, lifetime)
		return readErr
	})
	if !ctx.Fired() {
		t.Fatal("observation never reached the native-state inventory")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended fence read = %v, want pure interruption", err)
	}
}

// An existing unlaunched fence is returned only once its transaction proved
// it. A started operation's refusal is decided only once proven: a failed
// proof carries no class beside it.
func TestUnlaunchedFenceReturnsNothingBesideAFailedProof(t *testing.T) {
	deadline := time.Date(2026, time.March, 2, 3, 4, 5, 0, time.UTC)
	after := func() time.Time { return deadline.Add(time.Hour) }
	t.Run("existing fence", func(t *testing.T) {
		store, control, operation := newWorkspaceControlLifetime(t, deadline)
		first, err := operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), after)
		testassert.Must(t, err)
		store.SetFaultInjector(prooffixture.Fail(nil, []string{control.dir}))
		for attempt := range 2 {
			fence, sealErr := operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), after)
			if fence != nil || !errors.Is(sealErr, prooferr.ErrUncertainDurability) {
				t.Fatalf("attempt %d replay over a failing proof = %+v, %v", attempt, fence, sealErr)
			}
		}
		store.SetFaultInjector(nil)
		replay, err := operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), after)
		testassert.Must(t, err)
		if !reflect.DeepEqual(replay, first) {
			t.Fatalf("proven replay = %+v, want %+v", replay, first)
		}
	})
	t.Run("started operation", func(t *testing.T) {
		store, control, operation := newWorkspaceControlLifetime(t, deadline)
		testassert.Must(t, recordWorkspaceLifetimeIntent(t, operation, deadline))
		store.SetFaultInjector(prooffixture.Fail(nil, []string{control.dir}))
		fence, err := operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), after)
		store.SetFaultInjector(nil)
		if fence != nil || errors.Is(err, task.ErrAlreadyStarted) || !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("started operation over a failing proof = %+v, %v; want uncertain durability alone", fence, err)
		}
		fence, err = operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), after)
		if fence != nil || !errors.Is(err, task.ErrAlreadyStarted) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("started operation over a proven intent = %+v, %v; want already started", fence, err)
		}
	})
}

// A report that a task never started reads its permanent refusal without a
// barrier; a caller that settles the task on that refusal proves it first.
func TestUnlaunchedReportSyncsNothingAndItsProofProvesTheRefusal(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	permit, err := td.PrepareStop(strings.Repeat("e", 32), "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	proven, want, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
	if err != nil || !proven || want == "" {
		t.Fatalf("unlaunched proof = %v, %q, %v; want the refusal reference", proven, want, err)
	}

	observed := prooffixture.FailRecords(filepath.Join(td.Dir, "stop"))
	s.SetFaultInjector(observed)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	proven, reference, err := td.ReadUnlaunchedTaskReferenceContext(t.Context())
	if err != nil || !proven || reference != want || observed.Proofs() != 0 {
		t.Fatalf("unlaunched report = %v, %q, %v with %d proofs; want %q and no proof", proven, reference, err, observed.Proofs(), want)
	}
	if proven, _, err = td.ProveUnlaunchedTaskReferenceContext(t.Context()); proven || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proof over an unproven refusal = %v, %v; want uncertain durability", proven, err)
	}
}
