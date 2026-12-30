package observation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/observation/internal/heldstatusfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/maintenancefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/publicationfixture"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/queuefixture"
	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestAwaitInspectionPollCompletionDoesNotAdmitRunningWorker(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.WriteInspectionPollTestStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, false)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	var polls atomic.Int32
	client := admissionpollfixture.NewClient(t, bound, logPath, func(event queueprotocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && polls.Add(1) == 2 {
			cancel()
		}
	})
	facts, awaitErr := Await(ctx, operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if facts != nil || !errors.Is(awaitErr, inspectioncontract.ErrAdmissionExpired) || polls.Load() != 2 {
		t.Fatalf("local completion admitted a running worker: facts=%s polls=%d err=%v", facts, polls.Load(), awaitErr)
	}
	receipt, receiptErr := operation.ReceiptContext(t.Context())
	if receiptErr != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("running fixture was not independently matched: receipt=%+v err=%v", receipt, receiptErr)
	}
	if _, proofErr := operation.ReadProofContext(t.Context()); !errors.Is(proofErr, os.ErrNotExist) {
		t.Fatalf("running worker obtained independent exit proof: %v", proofErr)
	}
}

func TestAwaitInspectionPollWatchdogObservesFailureWithoutCompletion(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	failedPath := filepath.Join(filepath.Dir(logPath), "failed-status.json")
	admissionpollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
	admissionpollfixture.WriteInspectionPollTestStatus(t, failedPath, operation, true)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	var polls atomic.Int32
	published := make(chan error, 1)
	client := admissionpollfixture.NewClient(t, bound, logPath, func(event queueprotocol.CommandEvent) {
		if event.Stage != "completed" || !slices.Contains(event.Argv, "status") || polls.Add(1) != 1 {
			return
		}
		// Wait and capture have finished: the first observation stays running,
		// and the next watchdog sees failure without any local completion.
		renameErr := os.Rename(failedPath, statusPath)
		published <- renameErr
		if renameErr != nil {
			cancel()
		}
	})
	facts, awaitErr := Await(ctx, operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	select {
	case publishErr := <-published:
		if publishErr != nil {
			t.Fatal(publishErr)
		}
	default:
		t.Fatal("fixture never observed its initial running worker")
	}
	if facts != nil || !errors.Is(awaitErr, admissionfailure.ErrInspectionWorkerUnavailable) || polls.Load() != 2 {
		t.Fatalf("watchdog lost failed worker without completion: facts=%s polls=%d err=%v", facts, polls.Load(), awaitErr)
	}
	if completed, completionErr := inspectionCompletionHint(t.Context(), operation); completed || completionErr != nil {
		t.Fatalf("missing completion became a scheduling error or authority: completed=%t err=%v", completed, completionErr)
	}
}

func TestAwaitInspectionPollReadsRecordedProofBeforeQueue(t *testing.T) {
	_, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if recordErr := operation.RecordWorkerSuccessContext(t.Context(), job.ID); recordErr != nil {
		t.Fatal(recordErr)
	}
	// A queue read would dereference the nil supervisor. Only the independently
	// recorded exit, combined with the local completion, can finish admission.
	facts, awaitErr := Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if awaitErr != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("saved proof required another queue read: facts=%s err=%v", facts, awaitErr)
	}
}

func TestAwaitCompletedInspectionObservationPublishesTimelyExitProof(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	writeInspectionPollTestTerminalStatus(
		t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, true,
	)
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)

	facts, err := AfterDeadline(t.Context(), operation, client, inspectioncontract.ErrAdmissionExpired)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("timely completion was not published during observation grace: facts=%s err=%v", facts, err)
	}
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || !succeeded || result.Reason != inspectioncontract.ResultEligible {
		t.Fatalf("observation grace did not persist worker success: result=%+v succeeded=%t err=%v", result, succeeded, err)
	}
}

func TestAwaitCompletedInspectionObservationStartsIndependentControlWindow(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	createdAt := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - pueue.DefaultObservationTimeout - time.Second)
	operation := admissionpollfixture.NewInspectionPollTestOperationAt(t, store, bound, createdAt)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	admissionpollfixture.RewriteTerminationTime(t, store, operation, createdAt.Add(4*time.Millisecond))
	writeInspectionPollTestTerminalStatus(
		t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, true,
	)
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)

	facts, err := AfterDeadline(t.Context(), operation, client, inspectioncontract.ErrAdmissionExpired)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("expired admission clock shortened independent control observation: facts=%s err=%v", facts, err)
	}
}

func prepareInspectionPublication(t *testing.T, store *taskdir.Store, client *pueue.Client, record string) *inspectionop.Operation {
	t.Helper()
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, client)
	identity := operation.Request().SupervisorIdentity()
	label := identity.Label()
	job := queuestatus.Job{ID: 7, Group: identity.Group(), Label: &label}
	if record == "receipt.json" {
		claim, err := operation.ClaimSubmission(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err = claim.ConsumeInspectionSubmission(); err != nil {
			t.Fatal(err)
		}
		admissioneventfixture.WriteTerminalEventStatus(t, store, job, map[string]any{"Stashed": map[string]any{"enqueue_at": nil}})
	} else {
		admissionpollfixture.Complete(t, operation)
		admissioneventfixture.WriteTerminalEventStatus(t, store, job, admissioneventfixture.TerminalEventDoneState(false))
	}
	return operation
}

func TestInspectionPollKeepsPublicationUnlockFailure(t *testing.T) {
	for name, scenario := range map[string]publicationfixture.Failure{
		"worker-observation.json": {Record: "worker-observation.json"},
		"worker-with-cleanup":     {Record: "worker-observation.json", Cleanup: true},
		"receipt.json":            {Record: "receipt.json"},
		"receipt-with-cleanup":    {Record: "receipt.json", Cleanup: true},
		"before-receipt":          {Record: "receipt.json", Before: true},
		"after-receipt":           {Record: "receipt.json", After: true},
	} {
		t.Run(name, func(t *testing.T) {
			fault := scenario.Inject()
			store := supervisorfixtureinspection.NewInspectionStore(t)
			var enqueues atomic.Int32
			probe := maintenancefixture.New(t)
			client, _, _ := admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, admissionterminal.TerminalEvidence{}, probe.Launch, func(event queueprotocol.CommandEvent) {
				if event.Stage == "entry" && slices.Contains(event.Argv, "enqueue") && slices.Contains(event.Argv, "7") {
					enqueues.Add(1)
				}
			})
			operation := prepareInspectionPublication(t, store, client, scenario.Record)
			identity := operation.Request().SupervisorIdentity()
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
			defer cancel()
			facts, terminal, err := pollInspectionStatus(ctx, operation, client, &identity, admissionstagefixture.DiscardStageCleanup)
			if facts != nil || terminal || enqueues.Load() != 0 || probe.Count() != 0 {
				t.Errorf("poll: enqueues=%d maintenance=%d facts=%s terminal=%t err=%v", enqueues.Load(), probe.Count(), facts, terminal, err)
			}
			id := operation.Request().TaskID
			fault.CheckRelease(t, ctx, operation, err)
			store.SetFaultInjector(nil)
			retryInspectionPublication(t, store, id, client, scenario, &enqueues)
		})
	}
}

func TestInspectionStashedReceiptCleanupKeepsExactEnqueue(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	commands := inspectionSubmissionCommands{enqueueID: "7"}
	client, _, _ := admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, admissionterminal.TerminalEvidence{}, nil, commands.observe)
	operation := prepareInspectionPublication(t, store, client, "receipt.json")
	identity := operation.Request().SupervisorIdentity()
	ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	defer cancel()
	fault := &queuefixture.ReceiptCleanupFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	var reported []error
	facts, terminal, err := pollInspectionStatus(ctx, operation, client, &identity, func(err error) { reported = append(reported, err) })
	store.SetFaultInjector(nil)
	if !fault.Failed || len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) {
		t.Errorf("receipt cleanup: failed=%t diagnostics=%v", fault.Failed, reported)
	}
	receipt, receiptErr := operation.ReceiptContext(ctx)
	if receiptErr != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("recovered receipt=%+v err=%v", receipt, receiptErr)
	}
	if err != nil || facts != nil || terminal || commands.adds.Load() != 0 || commands.enqueues.Load() != 1 {
		t.Fatalf("stashed: facts=%s terminal=%t err=%v adds=%d enqueues=%d", facts, terminal, err, commands.adds.Load(), commands.enqueues.Load())
	}
}

func TestInspectionStashedReceiptCleanupStillChecksPermission(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	commands := inspectionSubmissionCommands{enqueueID: "7"}
	client, _, _ := admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, admissionterminal.TerminalEvidence{}, nil, commands.observe)
	scenario := publicationfixture.Failure{Record: "receipt.json", Cleanup: true, After: true}
	fault := scenario.Inject()
	operation := prepareInspectionPublication(t, store, client, scenario.Record)
	id := operation.Request().TaskID
	identity := operation.Request().SupervisorIdentity()
	ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	defer cancel()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	var reported []error
	// Check the queue callback before the poller's independent journal
	// reread could consume the same injected unlock failure.
	_, err := inspectionqueue.Reconcile(ctx, operation, client, identity, nil, func(err error) { reported = append(reported, err) })
	if len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) || !errors.Is(reported[0], unix.EACCES) || errors.Is(reported[0], unix.EIO) {
		t.Errorf("receipt cleanup diagnostics=%v", reported)
	}
	if !errors.Is(err, unix.EIO) || errors.Is(err, task.ErrStageCleanup) || fault.Unlocks() != 1 || commands.enqueues.Load() != 0 {
		t.Errorf("launch recheck: err=%v unlocks=%d enqueues=%d", err, fault.Unlocks(), commands.enqueues.Load())
	}
	if closeErr := operation.Close(); closeErr != nil || fault.Unlocks() != 2 {
		t.Fatalf("release: unlocks=%d err=%v", fault.Unlocks(), closeErr)
	}
	store.SetFaultInjector(nil)
	retryInspectionPublication(t, store, id, client, scenario, &commands.enqueues)
	if commands.adds.Load() != 0 {
		t.Fatalf("recovery created %d jobs", commands.adds.Load())
	}
}

func retryInspectionPublication(t *testing.T, store *taskdir.Store, id string, client *pueue.Client, scenario publicationfixture.Failure, enqueues *atomic.Int32) {
	t.Helper()
	retry, err := inspectionop.LoadOperationContext(t.Context(), store, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := retry.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if scenario.Record == "worker-observation.json" {
		if facts, _, terminal, readErr := inspectionproof.RecordedInspectionFacts(t.Context(), retry); facts != nil || !terminal || !errors.Is(readErr, admissionfailure.ErrInspectionWorkerUnavailable) {
			t.Fatalf("worker failure retry = %s, %t, %v", facts, terminal, readErr)
		}
		return
	}
	retryInspectionReceipt(t, retry, client, scenario.Before, enqueues)
}

func retryInspectionReceipt(t *testing.T, retry *inspectionop.Operation, client *pueue.Client, absent bool, enqueues *atomic.Int32) {
	t.Helper()
	identity, err := inspectionqueue.InspectionIdentityContext(t.Context(), retry)
	if err != nil || (absent && identity.NumericTaskID != nil) || (!absent && (identity.NumericTaskID == nil || *identity.NumericTaskID != 7)) {
		t.Fatalf("receipt retry = %v, %v", identity.NumericTaskID, err)
	}
	facts, terminal, err := pollInspectionStatus(t.Context(), retry, client, &identity, admissionstagefixture.DiscardStageCleanup)
	if err != nil || terminal || facts != nil || enqueues.Load() != 1 {
		t.Fatalf("receipt retry = %s, %t, %v enqueue=%d", facts, terminal, err, enqueues.Load())
	}
}

func TestAwaitCompletedInspectionObservationConsumesPendingStatusResult(t *testing.T) {
	gate := heldstatusfixture.New()
	fixture := newPendingStatusResultFixture(t, gate)
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, fixture.observeErr)
	if fixture.observation.Pending != pending {
		gate.Release()
		t.Fatalf("exact observation did not expose its retained result: observation=%+v err=%v", fixture.observation, fixture.observeErr)
	}
	gate.Release()
	facts, err := AfterDeadline(t.Context(),
		fixture.operation, fixture.client, errors.Join(inspectioncontract.ErrAdmissionExpired, fixture.observeErr),
	)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("pending status result was not accepted: facts=%s err=%v", facts, err)
	}
	admissionpollfixture.RequireCommandCount(t, fixture.logPath, 1)
}

type pendingStatusResultFixture struct {
	operation   *inspectionop.Operation
	client      *pueue.Client
	logPath     string
	observation queueobservation.InspectionObservation
	observeErr  error
}

// newPendingStatusResultFixture returns an exact status observation whose
// caller expired while the completed status command is held by gate.
func newPendingStatusResultFixture(t *testing.T, gate *heldstatusfixture.Gate) pendingStatusResultFixture {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	ctx := newInspectionDeadlineContext(t.Context())
	client := gate.Client(t, bound, logPath, ctx.Expire)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, client)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	writeInspectionPollTestTerminalStatus(
		t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, true,
	)

	identity := operation.Request().SupervisorIdentity()
	observation, observeErr := client.ReconcileInspection(ctx, identity)
	return pendingStatusResultFixture{
		operation: operation, client: client, logPath: logPath,
		observation: observation, observeErr: observeErr,
	}
}

func TestObserveCompletedInspectionRetainsGraceProbeAfterCallerExpiry(t *testing.T) {
	gate := heldstatusfixture.New()
	fixture := newGraceProbeFixture(t, gate)
	// Arm the finite caller deadline only after every fixture is published, so
	// slow setup cannot consume the window this probe exercises.
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), 10*time.Second)
	done := fixture.startGraceProbe(t, ctx, cancel)
	if err := gate.AwaitEntered(done, hanglimit.Duration); err != nil {
		t.Fatalf("%v; caller context: %v", err, ctx.Err())
	}
	ctx.Expire()
	got := heldstatusfixture.Await(t, done)
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, got.Err)
	if got.Facts != nil || !errors.Is(got.Err, context.DeadlineExceeded) || !errors.Is(got.Err, queueprotocol.ErrInFlight) {
		t.Fatalf("expired grace dropped its in-flight supervisor probe: facts=%s err=%v", got.Facts, got.Err)
	}
	gate.Release()
	admissionruntimefixture.DrainInspectionPending(t, pending)
	admissionpollfixture.RequireCommandCount(t, fixture.logPath, 1)
}

func TestGraceProbeHandshakeReportsEarlyProbeReturn(t *testing.T) {
	gate := heldstatusfixture.New()
	fixture := newGraceProbeFixture(t, gate)
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), 10*time.Second)
	// A caller deadline spent before observation starts must surface as the
	// probe's own error, not as a watchdog miss that hides it.
	ctx.Expire()
	done := fixture.startGraceProbe(t, ctx, cancel)
	if err := gate.AwaitEntered(done, hanglimit.Duration); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("handshake hid the probe's early return: %v", err)
	}
}

func TestHeldStatusCleanupReleasesBeforeClientClose(t *testing.T) {
	for _, tc := range []struct {
		name string
		hold func(*testing.T, *heldstatusfixture.Gate)
	}{
		{name: "grace probe", hold: holdGraceProbeStatus},
		{name: "pending status result", hold: holdPendingStatusResult},
		{name: "await poll caller deadline", hold: holdAwaitPollStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			heldstatusfixture.RequireFiniteCleanup(t, tc.hold)
		})
	}
}

func holdGraceProbeStatus(t *testing.T, gate *heldstatusfixture.Gate) {
	t.Helper()
	fixture := newGraceProbeFixture(t, gate)
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), 10*time.Second)
	done := fixture.startGraceProbe(t, ctx, cancel)
	if err := gate.AwaitEntered(done, hanglimit.Duration); err != nil {
		t.Fatal(err)
	}
}

func holdPendingStatusResult(t *testing.T, gate *heldstatusfixture.Gate) {
	t.Helper()
	fixture := newPendingStatusResultFixture(t, gate)
	admissionruntimefixture.AssertRetainedInspectionPending(t, fixture.observeErr)
}

type graceProbeFixture struct {
	operation *inspectionop.Operation
	client    *pueue.Client
	logPath   string
	gate      *heldstatusfixture.Gate
}

func newGraceProbeFixture(t *testing.T, gate *heldstatusfixture.Gate) graceProbeFixture {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	client := gate.Client(t, bound, logPath, nil)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, client)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	admissionpollfixture.WriteInspectionPollTestStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, false)
	return graceProbeFixture{operation: operation, client: client, logPath: logPath, gate: gate}
}

func (fixture graceProbeFixture) startGraceProbe(t *testing.T, ctx *deadlinefixture.ControllableDeadlineContext, cancel func()) <-chan heldstatusfixture.Result {
	t.Helper()
	return fixture.gate.Start(t, cancel, func() (json.RawMessage, error) {
		return observeCompletedInspection(ctx, fixture.operation, fixture.client, nil)
	})
}
