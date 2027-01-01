package observation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/observation/internal/heldstatusfixture"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionworkerfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/testutil/commandhold"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestAwaitInspectionPollRetainsPendingWithoutAnotherObservation(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	client, logPath := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	release := commandhold.Hold(t, logPath)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, client)
	admissionpollfixture.Complete(t, operation)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	facts, awaitErr := Await(ctx, operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, awaitErr)
	t.Cleanup(func() {
		release()
		admissionruntimefixture.DrainInspectionPending(t, pending)
	})
	if facts != nil || !errors.Is(awaitErr, queueprotocol.ErrInFlight) {
		t.Fatalf("pending observation changed admission result: facts=%s err=%v", facts, awaitErr)
	}
	invocations, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if count := strings.Count(string(invocations), "arg=status\n"); count != 1 {
		t.Fatalf("completion or watchdog overlapped the pending command: status count=%d log=%s", count, invocations)
	}
}

type inspectionStatusFailureCase struct {
	name        string
	status      []byte
	environment []string
	retry       bool
	underlying  func(*testing.T, error)
}

func TestInspectionStatusFailuresUseSharedClassification(t *testing.T) {
	for _, failure := range inspectionStatusFailureCases() {
		for _, path := range []string{"watchdog", "terminal"} {
			t.Run(failure.name+"/"+path, func(t *testing.T) {
				runInspectionStatusFailureCase(t, failure, path)
			})
		}
	}
}

func inspectionStatusFailureCases() []inspectionStatusFailureCase {
	return []inspectionStatusFailureCase{
		{
			name:   "malformed-json",
			status: []byte("{"),
			underlying: func(t *testing.T, err error) {
				t.Helper()
				var syntaxErr *json.SyntaxError
				if !errors.As(err, &syntaxErr) || !errors.Is(err, queueprotocol.ErrUnknown) {
					t.Fatalf("malformed status lost parser errors: %v", err)
				}
			},
		},
		{
			name:        "nonzero-exit",
			status:      []byte(`{"tasks":{},"groups":{}}`),
			environment: []string{"FAKE_STATUS_EXIT=23"},
			retry:       true,
			underlying: func(t *testing.T, err error) {
				t.Helper()
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 23 {
					t.Fatalf("nonzero status lost exit error: %v", err)
				}
			},
		},
	}
}

func runInspectionStatusFailureCase(t *testing.T, failure inspectionStatusFailureCase, path string) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	if err := os.WriteFile(statusPath, failure.status, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	client := admissionruntimefixture.NewObservedInspectionTestClient(t, bound, logPath, 10*time.Second, nil, failure.environment...)

	var observeErr error
	if path == "watchdog" {
		identity := operation.Request().SupervisorIdentity()
		_, _, observeErr = pollInspectionStatus(t.Context(), operation, client, &identity, admissionstagefixture.DiscardStageCleanup)
	} else {
		_, _, observeErr = terminalevent.Current(t.Context(), operation, client, 7)
	}
	if !errors.Is(observeErr, commandstatus.ErrStatusOperational) {
		t.Fatalf("completed status failure lost its operational cause: %v", observeErr)
	}
	retryErr := inspectionpoll.RetryCause(observeErr)
	if failure.retry != (retryErr != nil) {
		t.Fatalf("completed status retry = %t, want %t: %v", retryErr != nil, failure.retry, observeErr)
	}
	failure.underlying(t, observeErr)
	admissionpollfixture.RequireCommandCount(t, logPath, 1)
}

func TestAwaitInspectionRetriesTransientStatusUntilDurableProof(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	writeInspectionPollTestTerminalStatus(t, statusPath, operation, true)
	failOnce := filepath.Join(filepath.Dir(logPath), "status-failed-once")
	var polls atomic.Int32
	client := admissionpollfixture.NewClient(t, bound, logPath, func(event queueprotocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") {
			polls.Add(1)
		}
	}, "FAKE_STATUS_FAIL_ONCE="+failOnce)

	facts, err := Await(t.Context(), operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("transient operational status ended admission: facts=%s polls=%d err=%v", facts, polls.Load(), err)
	}
	if polls.Load() < 2 {
		t.Fatalf("admission did not retry the exact status observation: polls=%d", polls.Load())
	}
}

func TestInspectionAwaitStateReportsPersistentTransientStatusAtDeadline(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	admissionpollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
	client := admissionruntimefixture.NewObservedInspectionTestClient(t, bound, logPath, 10*time.Second, nil, "FAKE_STATUS_EXIT=23")
	ctx := newInspectionDeadlineContext(t.Context())
	state, err := newInspectionAwaitState(ctx, operation, client, inspectionqueue.Submission{})
	if err != nil {
		t.Fatal(err)
	}
	if facts, ended, observeErr := state.observe(ctx, operation, client); facts != nil || ended || observeErr != nil {
		t.Fatalf("first operational failure was not retained: facts=%s ended=%t err=%v", facts, ended, observeErr)
	}
	ctx.Expire()
	facts, ended, observeErr := state.observe(ctx, operation, client)
	if facts != nil || !ended || !errors.Is(observeErr, inspectioncontract.ErrAdmissionExpired) || !errors.Is(observeErr, commandstatus.ErrStatusOperational) {
		t.Fatalf("deadline lost persistent status failure: facts=%s ended=%t err=%v", facts, ended, observeErr)
	}
}

func TestInspectionValidNoMatchRemainsRetryable(t *testing.T) {
	for _, path := range []string{"watchdog", "terminal"} {
		t.Run(path, func(t *testing.T) {
			store := supervisorfixtureinspection.NewInspectionStore(t)
			bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
			operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
			writeInspectionPollTestNoMatchStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation)
			if err := os.WriteFile(logPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			client := admissionpollfixture.NewClient(t, bound, logPath, nil)

			if path == "watchdog" {
				identity := operation.Request().SupervisorIdentity()
				facts, observed, err := pollInspectionStatus(t.Context(), operation, client, &identity, admissionstagefixture.DiscardStageCleanup)
				if facts != nil || observed || err != nil {
					t.Fatalf("valid no-match stopped watchdog polling: facts=%s observed=%t err=%v", facts, observed, err)
				}
			} else if job, current, err := terminalevent.Current(t.Context(), operation, client, 7); current || err != nil || job.ID != 0 {
				t.Fatalf("valid no-match stopped terminal reconciliation: job=%+v current=%t err=%v", job, current, err)
			}
			admissionpollfixture.RequireCommandCount(t, logPath, 1)
		})
	}
}

func TestAwaitInspectionPollReturnsAtCallerDeadlineWithPendingCommand(t *testing.T) {
	gate := heldstatusfixture.New()
	ctx, logPath, done := startAwaitPollHeldStatus(t, gate)

	ready, cancelReady := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelReady()
	select {
	case <-gate.Entered():
	case got := <-done:
		gate.Release()
		t.Fatalf("inspection returned before its supervisor command was retained: facts=%s err=%v", got.Facts, got.Err)
	case <-ready.Done():
		gate.Release()
		t.Fatalf("supervisor command did not reach the controlled pending state: %v", ready.Err())
	}
	ctx.Expire()

	joinContext, cancelJoin := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelJoin()
	select {
	case got := <-done:
		if got.Facts != nil || !errors.Is(got.Err, inspectioncontract.ErrAdmissionExpired) || !errors.Is(got.Err, queueprotocol.ErrInFlight) {
			gate.Release()
			t.Fatalf("expired caller lost its stable pending result: facts=%s err=%v", got.Facts, got.Err)
		}
		pending := admissionruntimefixture.AssertRetainedInspectionPending(t, got.Err)
		gate.Release()
		admissionruntimefixture.DrainInspectionPending(t, pending)
	case <-joinContext.Done():
		gate.Release()
		<-done
		t.Fatalf("inspection did not return after its caller deadline: %v", joinContext.Err())
	}

	invocations, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if count := strings.Count(string(invocations), "arg=status\n"); count != 1 {
		t.Fatalf("deadline started another supervisor observation: status count=%d log=%s", count, invocations)
	}
}

// startAwaitPollHeldStatus starts admission polling against a running worker
// whose status command gate holds; the caller deadline is armed after setup.
func startAwaitPollHeldStatus(t *testing.T, gate *heldstatusfixture.Gate) (*deadlinefixture.ControllableDeadlineContext, string, <-chan heldstatusfixture.Result) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	admissionpollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
	client := gate.Client(t, bound, logPath, nil)

	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), 10*time.Second)
	done := gate.Start(t, cancel, func() (json.RawMessage, error) {
		return Await(ctx, operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	})
	return ctx, logPath, done
}

func holdAwaitPollStatus(t *testing.T, gate *heldstatusfixture.Gate) {
	t.Helper()
	_, _, done := startAwaitPollHeldStatus(t, gate)
	if err := gate.AwaitEntered(done, hanglimit.Duration); err != nil {
		t.Fatal(err)
	}
}

func TestInspectionAwaitStateUsesExactObservationAfterCompletion(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	writeInspectionPollTestTerminalStatus(
		t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, true,
	)
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)
	state, err := newInspectionAwaitState(t.Context(), operation, client, inspectionqueue.Submission{})
	if err != nil {
		t.Fatal(err)
	}

	facts, ended, err := state.observe(t.Context(), operation, client)
	if string(facts) != "{\"eligible\":true}\n" || !ended || err != nil {
		t.Fatalf("exact observation did not accept completion: facts=%s ended=%t err=%v", facts, ended, err)
	}
	invocations, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(invocations), "arg=label="+operation.Request().SupervisorIdentity().Label()+"\n") {
		t.Fatalf("completion used a root-wide queue snapshot: %s", invocations)
	}
}

func TestAwaitInspectionPollRejectsMalformedCompletionBeforeQueue(t *testing.T) {
	store, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	path := filepath.Join(store.Root, "inspections", operation.Request().TaskID, "completion.json")
	if writeErr := os.WriteFile(path, []byte(`{}`), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if completed, completionErr := inspectionCompletionHint(t.Context(), operation); completed || completionErr == nil || errors.Is(completionErr, os.ErrNotExist) {
		t.Fatalf("malformed completion became a usable or absent hint: completed=%t err=%v", completed, completionErr)
	}
	facts, awaitErr := Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if facts != nil || awaitErr == nil || errors.Is(awaitErr, os.ErrNotExist) {
		t.Fatalf("malformed completion reached queue observation: facts=%s err=%v", facts, awaitErr)
	}
}

func TestAwaitInspectionPollDoesNotProbeAfterAdmissionDeadline(t *testing.T) {
	_, operation := admissionworkerfixture.NewInspectionWorkerOperation(t, time.Unix(100, 0).UTC())
	facts, awaitErr := Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if facts != nil || !errors.Is(awaitErr, inspectioncontract.ErrAdmissionExpired) {
		t.Fatalf("expired admission reached queue observation: facts=%s err=%v", facts, awaitErr)
	}
}

func TestAwaitInspectionNormalizesJournalLockDeadline(t *testing.T) {
	_, operation := admissionworkerfixture.NewInspectionWorkerOperation(t, time.Now().UTC())
	journalTimeout := errors.Join(context.DeadlineExceeded, task.ErrLockBusy)
	t.Run("keeps a local journal ceiling distinct", func(t *testing.T) {
		got := normalizeInspectionAwaitError(t.Context(), operation, journalTimeout)
		if errors.Is(got, inspectioncontract.ErrAdmissionExpired) || !errors.Is(got, context.DeadlineExceeded) || !errors.Is(got, task.ErrLockBusy) {
			t.Fatalf("local journal deadline changed admission classification: %v", got)
		}
	})
	t.Run("classifies the caller admission deadline", func(t *testing.T) {
		ctx := newInspectionDeadlineContext(t.Context())
		ctx.Expire()
		got := normalizeInspectionAwaitError(ctx, operation, journalTimeout)
		if !errors.Is(got, inspectioncontract.ErrAdmissionExpired) || !errors.Is(got, context.DeadlineExceeded) || !errors.Is(got, task.ErrLockBusy) {
			t.Fatalf("admission deadline lost the local journal error: %v", got)
		}
	})
}

type inspectionDeadlineContext struct {
	parent context.Context
	done   chan struct{}
	once   sync.Once
}

func newInspectionDeadlineContext(parent context.Context) *inspectionDeadlineContext {
	return &inspectionDeadlineContext{parent: parent, done: make(chan struct{})}
}

func (ctx *inspectionDeadlineContext) Deadline() (time.Time, bool) { return time.Time{}, false }

func (ctx *inspectionDeadlineContext) Done() <-chan struct{} { return ctx.done }

func (ctx *inspectionDeadlineContext) Err() error {
	select {
	case <-ctx.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (ctx *inspectionDeadlineContext) Value(key any) any { return ctx.parent.Value(key) }

func (ctx *inspectionDeadlineContext) Expire() { ctx.once.Do(func() { close(ctx.done) }) }

func writeInspectionPollTestTerminalStatus(t *testing.T, path string, operation *inspectionop.Operation, succeeded bool) {
	t.Helper()
	result := "Killed"
	if succeeded {
		result = "Success"
	}
	admissionpollfixture.WriteInspectionPollTestState(t, path, operation, map[string]any{
		"Done": map[string]any{"enqueued_at": admissionpollfixture.InspectionPollStamp, "start": admissionpollfixture.InspectionPollStamp, "end": admissionpollfixture.InspectionPollStamp, "result": result},
	})
}

func writeInspectionPollTestNoMatchStatus(t *testing.T, path string, operation *inspectionop.Operation) {
	t.Helper()
	identity := operation.Request().SupervisorIdentity()
	data, err := json.Marshal(map[string]any{
		"tasks":  map[string]any{},
		"groups": map[string]any{identity.Group(): map[string]any{"status": "Running", "parallel_tasks": 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
