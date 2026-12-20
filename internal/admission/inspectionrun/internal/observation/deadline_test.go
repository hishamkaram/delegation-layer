package observation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/observation/internal/heldstatusfixture"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"golang.org/x/sys/unix"
)

func TestInspectionAwaitKeepsRecordedDeadlineUnlockFault(t *testing.T) {
	store, operation := prooffixture.Completed(t)
	prooffixture.FailDeadlineUnlock(t, store, operation, prooffixture.LifetimeLaunchReadLock, supervisortimeout.InspectionStatusWatchdog+200*time.Millisecond)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), supervisortimeout.InspectionStatusWatchdog)
		defer cancel()
		facts, _, _, err := inspectionproof.RecordedInspectionFacts(ctx, operation)
		prooffixture.RequireDeadlineAndUnlockFault(t, facts, err)
		facts, err = finalizeInspectionAwait(ctx, operation, facts, err, admissionstagefixture.DiscardStageCleanup)
		prooffixture.RequireDeadlineAndUnlockFault(t, facts, err)
	})
}

// A retry would succeed because all of the evidence is already durable.
// Inject the joined failure at the journal boundary without retaining a
// lease, so a second read can actually replace the first error.
type firstInspectionReadFault struct {
	faultfixture.BaseFaultInjector
	err error
}

func (*firstInspectionReadFault) OnLockFileBarrier(string) error      { return nil }
func (*firstInspectionReadFault) OnLockParentDirBarrier(string) error { return nil }

func (f *firstInspectionReadFault) OnFlock(path string, operation int) error {
	if operation&unix.LOCK_EX == 0 || !strings.HasSuffix(path, ".operation.lock") {
		return nil
	}
	err := f.err
	f.err = nil
	return err
}

func TestInspectionAwaitKeepsFaultDespiteReadableProof(t *testing.T) {
	for _, trigger := range []error{task.ErrLockBusy, context.DeadlineExceeded} {
		t.Run(trigger.Error(), func(t *testing.T) {
			store, operation := prooffixture.Completed(t)
			fault := &firstInspectionReadFault{err: errors.Join(trigger, unix.EIO)}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			facts, _, _, readErr := inspectionproof.RecordedInspectionFacts(t.Context(), operation)
			if fault.err != nil || facts != nil || !errors.Is(readErr, trigger) || !errors.Is(readErr, unix.EIO) {
				t.Fatalf("first read = %s, %v; want mixed journal failure", facts, readErr)
			}
			if retryInspectionJournalContention(t.Context(), operation, readErr) {
				t.Error("treated a native failure as retryable journal contention")
			}
			facts, err := finalizeInspectionAwait(t.Context(), operation, facts, readErr, admissionstagefixture.DiscardStageCleanup)
			if facts != nil || !errors.Is(err, trigger) || !errors.Is(err, unix.EIO) {
				t.Errorf("final decision = %s, %v; want mixed journal failure", facts, err)
			}
			facts, _, terminal, err := inspectionproof.RecordedInspectionFacts(t.Context(), operation)
			if err != nil || !terminal || string(facts) != "{\"eligible\":true}\n" {
				t.Fatalf("fresh read = %s, %t, %v; want eligible facts", facts, terminal, err)
			}
		})
	}
}

func awaitInspectionWithNativeReadFault(t *testing.T, ctx context.Context, operation *inspectionop.Operation, source string) (json.RawMessage, error) {
	t.Helper()
	if source == "receipt" {
		return Await(ctx, operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	}
	facts, _, _, err := inspectionproof.RecordedInspectionFacts(ctx, operation)
	if facts != nil || !errors.Is(err, unix.EIO) || ctx.Err() != nil {
		t.Fatalf("first read = %s, %v, caller = %v; want the native failure", facts, err, ctx.Err())
	}
	return finalizeInspectionAwait(ctx, operation, facts, err, admissionstagefixture.DiscardStageCleanup)
}

func TestInspectionAwaitSeparatesJournalAndObserverFailures(t *testing.T) {
	for _, source := range []string{"receipt", "recorded facts", "external observer"} {
		t.Run(source, func(t *testing.T) {
			store, operation := prooffixture.Completed(t)
			if source == "external observer" {
				facts, err := finalizeInspectionAwait(t.Context(), operation, nil, unix.EIO, admissionstagefixture.DiscardStageCleanup)
				if err != nil || string(facts) != "{\"eligible\":true}\n" {
					t.Fatalf("observer failure overrode durable facts: %s, %v", facts, err)
				}
				return
			}
			fault := &firstInspectionReadFault{err: unix.EIO}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			facts, err := awaitInspectionWithNativeReadFault(t, t.Context(), operation, source)
			if fault.err != nil || facts != nil || !errors.Is(err, unix.EIO) {
				t.Errorf("await = %s, %v; want the native journal fault", facts, err)
			}
			facts, err = Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
			if err != nil || string(facts) != "{\"eligible\":true}\n" {
				t.Fatalf("retry = %s, %v; want eligible facts", facts, err)
			}
		})
	}
}

func TestInspectionAwaitDoesNotWaitOnItsFailedUnlock(t *testing.T) {
	for _, source := range []string{"receipt", "recorded facts"} {
		t.Run(source, func(t *testing.T) {
			store, operation := prooffixture.Completed(t)
			// No lock delay. The unlock alone fails, and only Close can release it.
			prooffixture.FailDeadlineUnlock(t, store, operation, 1, 0)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), supervisortimeout.InspectionStatusWatchdog)
				defer cancel()
				facts, err := awaitInspectionWithNativeReadFault(t, ctx, operation, source)
				if facts != nil || !errors.Is(err, unix.EIO) || ctx.Err() != nil || errors.Is(err, task.ErrLockBusy) {
					t.Fatalf("await = %s, %v, caller = %v; want the original unlock failure without a second wait", facts, err, ctx.Err())
				}
			})
		})
	}
}

func TestInspectionCompletionChecksKeepNativeReadFailure(t *testing.T) {
	for name, read := range map[string]func(context.Context, *inspectionop.Operation) (bool, error){
		"completion hint": inspectionCompletionHint,
		"acceptance":      inspectionlifetime.TimelyCompletion,
	} {
		t.Run(name, func(t *testing.T) {
			store, operation := prooffixture.Completed(t)
			fault := &firstInspectionReadFault{err: unix.EIO}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			ready, err := read(t.Context(), operation)
			if ready || fault.err != nil || !errors.Is(err, unix.EIO) {
				t.Fatalf("completion check = %v, %v; want the native failure", ready, err)
			}
			facts, err := finalizeInspectionAwait(t.Context(), operation, nil, err, admissionstagefixture.DiscardStageCleanup)
			if facts != nil || !errors.Is(err, unix.EIO) {
				t.Fatalf("final decision = %s, %v; want the native failure", facts, err)
			}
		})
	}
}

func TestInspectionPollRetainsPendingWhenTheProofReadFails(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.WriteInspectionPollTestStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, false)
	ctx := newInspectionDeadlineContext(t.Context())
	gate := heldstatusfixture.New()
	client := gate.Client(t, bound, logPath, func() {
		store.SetFaultInjector(&firstInspectionReadFault{err: unix.EIO})
		ctx.Expire()
	})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	facts, err := Await(ctx, operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if facts != nil || !errors.Is(err, unix.EIO) || errors.Is(err, inspectioncontract.ErrAdmissionExpired) {
		t.Fatalf("await = %s, %v; want the failed journal read", facts, err)
	}
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, err)
	gate.Release()
	admissionruntimefixture.DrainInspectionPending(t, pending)
	admissionpollfixture.RequireCommandCount(t, logPath, 1)
}

func pendingManagedInspection(t *testing.T, gate *heldstatusfixture.Gate) (*taskdir.Store, *inspectionDeadlineContext, pendingStatusResultFixture) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	ctx := newInspectionDeadlineContext(t.Context())
	client := gate.Client(t, bound, logPath, ctx.Expire)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, client, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.Complete(t, operation)
	writeInspectionPollTestTerminalStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, true)
	observed, statusErr := client.ReconcileInspection(ctx, operation.Request().SupervisorIdentity())
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, statusErr)
	t.Cleanup(func() {
		gate.Release()
		admissionruntimefixture.DrainInspectionPending(t, pending)
	})
	if observed.Pending != pending {
		t.Fatal("status command did not retain its exact observation")
	}
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	return store, ctx, pendingStatusResultFixture{operation: operation, client: client, logPath: logPath, observation: observed, observeErr: statusErr}
}

func requireInspectionPendingHandoff(t *testing.T, gate *heldstatusfixture.Gate, fixture pendingStatusResultFixture, err error, preserveMetadata bool) {
	t.Helper()
	pending := fixture.observation.Pending
	if admissionruntimefixture.AssertRetainedInspectionPending(t, err) != pending {
		t.Fatal("journal failure replaced the pending command")
	}
	if preserveMetadata {
		var original, retained *pueue.InFlightError
		if !errors.As(fixture.observeErr, &original) || !errors.As(err, &retained) || retained != original {
			t.Fatal("journal failure replaced the supervisor's detach metadata")
		}
	}
	done := gate.Start(t, gate.Release, func() (json.RawMessage, error) {
		return nil, fixture.client.CloseAfterPending(err)
	})
	if got := heldstatusfixture.Await(t, done); got.Err != nil {
		t.Fatal(got.Err)
	}
	admissionruntimefixture.AssertRetainedInspectionPending(t, err)
	admissionpollfixture.RequireCommandCount(t, fixture.logPath, 1)
}

// Hold a real status command through a failed journal read. The same command
// must own its completion when the supervisor client is handed back.
func TestFailedInspectionReadRetainsPendingCommand(t *testing.T) {
	for _, step := range []string{"final proof", "final native read", "grace proof", "pending identity"} {
		t.Run(step, func(t *testing.T) {
			gate := heldstatusfixture.New()
			store, ctx, fixture := pendingManagedInspection(t, gate)
			store.SetFaultInjector(&prooffixture.DirectoryFault{Fail: 1})
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			want := prooferr.ErrUncertainDurability
			if step == "final native read" {
				store.SetFaultInjector(&firstInspectionReadFault{err: unix.EIO})
				want = unix.EIO
			}
			var facts json.RawMessage
			var err error
			switch step {
			case "grace proof":
				facts, err = AfterDeadline(t.Context(), fixture.operation, fixture.client, prooferr.Classify(inspectioncontract.ErrAdmissionExpired, fixture.observeErr))
			case "pending identity":
				observation, readErr := awaitPendingCompletedInspection(t.Context(), fixture.operation, fixture.client, fixture.observation.Pending)
				facts, err = observation.facts, readErr
			default:
				facts, err = finalizeInspectionAwait(ctx, fixture.operation, nil, fixture.observeErr, admissionstagefixture.DiscardStageCleanup)
			}
			if facts != nil || !errors.Is(err, want) || errors.Is(err, inspectioncontract.ErrAdmissionExpired) {
				t.Fatalf("pending read = %s, %v; want %v", facts, err, want)
			}
			requireInspectionPendingHandoff(t, gate, fixture, err, step != "pending identity")
		})
	}
}

func TestPostDeadlineObservationKeepsUnlockFault(t *testing.T) {
	withExpiredPendingInspection(t, func(t *testing.T, operation *inspectionop.Operation, store *taskdir.Store, supervisor *pueue.Client) {
		window := operation.Deadline().Add(pueue.PrivateStatusObservationTimeout)
		prooffixture.FailDeadlineUnlock(t, store, operation, pendingScanReadLocks+pendingScanDeadlineLock, time.Until(window)+200*time.Millisecond)
		facts, err := AfterDeadline(t.Context(), operation, supervisor, inspectioncontract.ErrAdmissionExpired)
		prooffixture.RequireDeadlineAndUnlockFault(t, facts, err)
	})
}

// pendingScanReadLocks is the number of exclusive operation-lock acquisitions
// in one recorded-facts scan of a registered inspection without a result,
// and pendingScanDeadlineLock is the acquisition in that scan whose
// transaction meets the deadline and then proves.
const (
	pendingScanReadLocks    = 8
	pendingScanDeadlineLock = 5
)

// withExpiredPendingInspection runs the check on a managed inspection with a registered lifetime
// and no result, whose admission deadline passed recently enough that the
// post-deadline observation window is still open.
func withExpiredPendingInspection(t *testing.T, check func(t *testing.T, operation *inspectionop.Operation, store *taskdir.Store, supervisor *pueue.Client)) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	// Bind the supervisor outside the clock used for journal deadlines.
	synctest.Test(t, func(t *testing.T) {
		createdAt := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - pueue.PrivateStatusObservationTimeout + 5*time.Second)
		operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, createdAt, taskmeta.RunnerOwnershipManaged)
		admissionpollfixture.Complete(t, operation)
		_, err := operation.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "pending-inspection", BootID: "pending-boot", Deadline: operation.Deadline()})
		if err != nil {
			t.Fatal(err)
		}
		_, err = operation.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "pending-inspection", BootID: "pending-boot", Deadline: operation.Deadline()})
		if err != nil {
			t.Fatal(err)
		}
		if !operation.Expired(time.Now()) || !time.Now().Before(operation.Deadline().Add(pueue.PrivateStatusObservationTimeout)) {
			t.Fatal("fixture operation is not inside its post-deadline observation window")
		}
		check(t, operation, store, bound)
	})
}

// Inside the post-deadline observation window, an observation read that meets
// the window's deadline and then fails its proof returns that failed proof,
// never admission expiry in its place. The retry, after the window, reports
// the proven expiry.
func TestPostDeadlineObservationKeepsAFailedProofBesideTheWindowDeadline(t *testing.T) {
	withExpiredPendingInspection(t, func(t *testing.T, operation *inspectionop.Operation, store *taskdir.Store, supervisor *pueue.Client) {
		window := operation.Deadline().Add(pueue.PrivateStatusObservationTimeout)
		store.SetFaultInjector(&prooffixture.DeadlineFault{At: pendingScanReadLocks + pendingScanDeadlineLock, Wait: time.Until(window) + 200*time.Millisecond})
		t.Cleanup(func() { store.SetFaultInjector(nil) })
		facts, err := AfterDeadline(t.Context(), operation, supervisor, inspectioncontract.ErrAdmissionExpired)
		prooffixture.RequireDeadlineBesideFailedProof(t, "post-deadline observation", facts, err)
		store.SetFaultInjector(nil)
		facts, err = AfterDeadline(t.Context(), operation, supervisor, inspectioncontract.ErrAdmissionExpired)
		if !errors.Is(err, inspectioncontract.ErrAdmissionExpired) || errors.Is(err, prooferr.ErrUncertainDurability) || facts != nil {
			t.Fatalf("post-deadline observation retry = %s, %v; want the proven expiry", facts, err)
		}
	})
}
