package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/interruptproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuewindow"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootidentity"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootstop"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/statusfact"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/timeoutproof"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	taskofferread "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	taskprojected "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// A concrete evidence or control fault is the authoritative collect error. The
// automatic continuation offer is optional observation and must never ride
// along with it.
func TestCollectConcreteFaultCarriesNoAutomaticContinuation(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	// Paired control: the unfaulted interruption still offers the continuation.
	interruptproof.Envelope(t, fixture.req.TaskID, rebootCollect(t, fixture).response, "observed", "continue_task")

	stdout := filepath.Join(fixture.td.Dir, "raw", "stdout")
	if err := os.Remove(stdout); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stdout, 0o700); err != nil {
		t.Fatal(err)
	}
	collected := rebootCollect(t, fixture)
	if collected.code == 0 || !errors.Is(collected.err, task.ErrEvidenceFault) {
		t.Fatalf("collect with faulted raw evidence = code %d err=%v, want %v", collected.code, collected.err, task.ErrEvidenceFault)
	}
	response := collected.response
	if response.Continuation != nil || response.Status == "interrupted" || (response.Failure != nil && response.Failure.NextAction == "continue_task") {
		t.Fatalf("faulted collect advertised continuation: status=%q continuation=%+v failure=%+v", response.Status, response.Continuation, response.Failure)
	}
}

// runRebootStatusJSON runs the public `status --json` command with the
// production lifecycle observer over the reboot fixture.
func runRebootStatusJSON(t *testing.T, fixture *rebootFixture) (int, controlresponse.Envelope) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run([]string{"status", fixture.req.TaskID, "--root", fixture.root, "--json"}, &stdout, &stderr, rebootDependencies(t, fixture))
	return code, historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
}

// A concrete fault found after the supervisor was prepared is status's
// authoritative result, exactly like collect's. The saved supervisor receipt is
// read only after preparation, so a malformed one is a concrete final-status
// fault. The optional continuation offer, and the guidance derived from it,
// must not ride along with the failed exit.
func TestStatusConcreteFaultCarriesNoAutomaticContinuation(t *testing.T) {
	t.Parallel()
	malformed := []byte("{")
	var decodeProbe struct{}
	wantDiagnostic := json.Unmarshal(malformed, &decodeProbe)
	if wantDiagnostic == nil {
		t.Fatal("fixture bytes are not malformed JSON")
	}
	for _, tc := range []struct {
		name       string
		prepare    func(*testing.T, *rebootFixture)
		wantStatus string
	}{
		{name: "interrupted", wantStatus: "interrupted", prepare: func(*testing.T, *rebootFixture) {}},
		{name: "budget timeout", wantStatus: "timed_out", prepare: func(t *testing.T, fixture *rebootFixture) {
			rebootstop.Record(t, fixture.td, "budget", "budget")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
			tc.prepare(t, fixture)
			// Paired control: the unfaulted observation offers the continuation.
			code, control := runRebootStatusJSON(t, fixture)
			if code != 0 || control.Status != tc.wantStatus || control.Continuation == nil || !control.Continuation.Resumable {
				t.Fatalf("unfaulted status = code %d %+v, want exit 0 %s with a resumable offer", code, control, tc.wantStatus)
			}

			testfile.Write(t, filepath.Join(fixture.td.Dir, "supervisor.ref.json"), malformed)
			if err := os.WriteFile(fixture.commandLog, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			code, response := runRebootStatusJSON(t, fixture)
			commands, err := os.ReadFile(fixture.commandLog)
			if err != nil || !strings.Contains(string(commands), "status") {
				t.Fatalf("supervisor preparation did not run before the fault: commands=%q err=%v", commands, err)
			}
			requireFaultedStatusResponse(t, code, response, "supervisor.ref.json")
			statusfact.Require(t, response, controlresponse.ControlFact{ResourceKind: "task", ResourceID: fixture.req.TaskID, FactKind: "evidence_record", Name: "supervisor.ref.json", ReasonCode: "supervisor_receipt_unavailable", NextAction: "inspect_task"})
			if strings.Contains(response.Error, wantDiagnostic.Error()) {
				t.Fatal("status published the unrestricted decoder cause")
			}
		})
	}
}

// requireFaultedStatusResponse checks a concrete status fault: exit 1 with its
// diagnostics retained, and no automatic guidance, outcome, or payload.
func requireFaultedStatusResponse(t *testing.T, code int, response controlresponse.Envelope, diagnostics ...string) {
	t.Helper()
	for _, diagnostic := range diagnostics {
		if code != 1 || !strings.Contains(response.Error, diagnostic) {
			t.Fatalf("faulted status = code %d error=%q, want exit 1 retaining %q", code, response.Error, diagnostic)
		}
	}
	failure := response.Failure
	if response.Continuation != nil || response.Status == "interrupted" || response.Status == "timed_out" || response.Outcome != nil || response.Payload != nil || (failure != nil && (failure.Code == "task_interrupted" || failure.NextAction == "continue_task")) {
		t.Fatalf("faulted status advertised automatic guidance or evidence: status=%q continuation=%+v failure=%+v outcome=%+v payload=%+v", response.Status, response.Continuation, failure, response.Outcome, response.Payload)
	}
}

// lateStatusFault records every supervisor command and, once armed, corrupts
// the queue status payload at the entry of the next `status --json`, before the
// real command starts. The fault therefore lands after supervisor preparation.
type lateStatusFault struct {
	path    string
	payload []byte

	mu      sync.Mutex
	armed   bool
	entries [][]string
	exits   []int
	hookErr error
}

func (f *lateStatusFault) observe(event queueprotocol.CommandEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch event.Stage {
	case "entry":
		f.entries = append(f.entries, slices.Clone(event.Argv))
		if f.armed && historicalcommand.Contains(event.Argv, "status", "--json") {
			f.hookErr = errors.Join(f.hookErr, os.WriteFile(f.path, f.payload, 0o600))
			f.armed = false
		}
	case "completed":
		f.exits = append(f.exits, event.ExitCode)
	}
}

func (f *lateStatusFault) reset(armed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.armed, f.entries, f.exits = armed, nil, nil
}

func (f *lateStatusFault) snapshot() (entries [][]string, exits []int, hookErr error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.entries), slices.Clone(f.exits), f.hookErr
}

func countStatusJSON(entries [][]string) int {
	count := 0
	for _, argv := range entries {
		if historicalcommand.Contains(argv, "status", "--json") {
			count++
		}
	}
	return count
}

// The queue status read itself fails after preparation succeeded: the real
// status command exits zero with a malformed payload. Preparation never reads
// status here, so this is the actual final-status fault. It joins
// ErrStatusOperational with ErrUnknown, so it is not pure uncertainty.
func TestStatusMalformedFinalStatusCarriesNoAutomaticContinuation(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	rebootproof.RequireClosedPreconditions(t, fixture.td, &fixture.req)
	probefixture.ListenSupervisorProbeTestEndpoint(t, fixture.predecessor.Endpoint)
	healthy, err := os.ReadFile(fixture.statusPath)
	if err != nil {
		t.Fatal(err)
	}
	fault := &lateStatusFault{path: fixture.statusPath, payload: []byte("{")}
	fixture.options.Observer = fault.observe
	t.Cleanup(func() {
		if restoreErr := os.WriteFile(fixture.statusPath, healthy, 0o600); restoreErr != nil {
			t.Error(restoreErr)
		}
	})

	// Paired control: the healthy queue read offers the continuation.
	code, control := runRebootStatusJSON(t, fixture)
	entries, _, hookErr := fault.snapshot()
	if code != 0 || control.Status != "interrupted" || control.Continuation == nil || !control.Continuation.Resumable || countStatusJSON(entries) != 1 || hookErr != nil {
		t.Fatalf("healthy status = code %d %+v status commands=%d hook=%v, want exit 0 interrupted with one status --json", code, control, countStatusJSON(entries), hookErr)
	}

	fault.reset(true)
	code, response := runRebootStatusJSON(t, fixture)
	fault.requireOneCompletedStatus(t)
	requireFaultedStatusResponse(t, code, response, queueprotocol.ErrUnknown.Error(), commandstatus.ErrStatusOperational.Error())
}

// requireOneCompletedStatus proves the fault was injected before exactly one
// real status command, which completed with exit zero, and that observation
// stayed read-only.
func (f *lateStatusFault) requireOneCompletedStatus(t *testing.T) {
	t.Helper()
	entries, exits, hookErr := f.snapshot()
	if hookErr != nil {
		t.Fatalf("late status fault was not injected: %v", hookErr)
	}
	if countStatusJSON(entries) != 1 || !slices.Equal(exits, []int{0}) {
		t.Fatalf("status commands = %q exits=%v, want exactly one status --json that completed with exit 0", entries, exits)
	}
	assertObservationPhaseNoMutation(t, entries)
}

// Pure queue uncertainty keeps its historical exit-zero contract: the
// diagnostic is retained and the continuation offer is still observed.
func TestStatusPureUncertaintyKeepsInterruptionOffer(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	// An empty queue is a successful read that no longer lists the task.
	if err := os.WriteFile(fixture.statusPath, []byte(`{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, response := runRebootStatusJSON(t, fixture)
	if code != 0 || !strings.Contains(response.Error, queueprotocol.ErrUnknown.Error()) {
		t.Fatalf("uncertain status = code %d error=%q, want exit 0 retaining %q", code, response.Error, queueprotocol.ErrUnknown)
	}
	failure := response.Failure
	if response.Status != "interrupted" || response.Continuation == nil || !response.Continuation.Resumable || failure == nil || failure.Code != "task_interrupted" || failure.NextAction != "continue_task" {
		t.Fatalf("uncertain status dropped the interruption offer: status=%q continuation=%+v failure=%+v", response.Status, response.Continuation, failure)
	}
}

func TestSimultaneousUserAndBudgetStopReportsExplicitCancellation(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	rebootstop.Record(t, fixture.td, strings.Repeat("c", 32), "user")
	rebootstop.Record(t, fixture.td, "budget", "budget")
	// Cancellation changes guidance only: status still succeeds and collect still
	// ends as a finite pending observation.
	for _, tc := range []struct {
		result   commandResult
		wantCode int
	}{{rebootStatus(t, fixture), 0}, {rebootCollect(t, fixture), 3}} {
		result, response := tc.result, tc.result.response
		if result.code != tc.wantCode || result.err != nil {
			t.Fatalf("%s cancelled timeout exit = %d err=%v, want %d", response.Command, result.code, result.err, tc.wantCode)
		}
		if response.Status != "timed_out" || response.Continuation == nil || response.Continuation.Resumable {
			t.Fatalf("%s cancelled timeout = %+v", response.Command, response)
		}
		if response.Continuation.ContinueCommand != "" || response.Continuation.Reason != "task was cancelled by the user" {
			t.Fatalf("cancelled timeout offered a command or wrong reason: %+v", response.Continuation)
		}
		failure := response.Failure
		if failure == nil || failure.Code != "task_cancelled" || failure.Stage != response.Command || failure.NextAction != "stop_and_report" {
			t.Fatalf("%s failure = %+v, want task_cancelled/stop_and_report", response.Command, failure)
		}
	}
}

// A terminated budget stop uses the same canonical session resolver as an
// interruption: recorded input survives the stop record, and only a genuinely
// absent session is an unavailable offer.
func TestBudgetTimeoutKeepsRecordedInputSession(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	requireInterruptedExitCodes(t, fixture, "recorded_input", "continue_task")
	rebootstop.Record(t, fixture.td, "budget", "budget")
	observed := rebootStatus(t, fixture)
	continuation := observed.response.Continuation
	if observed.code != 0 || observed.response.Status != "timed_out" || continuation == nil || !continuation.Resumable || continuation.SessionSource != "recorded_input" || continuation.ContinueCommand == "" {
		t.Fatalf("budget timeout with recorded input = code %d %+v continuation=%+v", observed.code, observed.response, continuation)
	}
}

func TestBudgetTimeoutWithoutAnySessionIsUnavailable(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	rebootstop.Record(t, fixture.td, "budget", "budget")
	observed := rebootStatus(t, fixture)
	continuation := observed.response.Continuation
	if observed.code != 0 || observed.err != nil || observed.response.Status != "timed_out" || continuation == nil || continuation.Resumable || continuation.SessionSource != "" || continuation.Reason != "provider session identity is unavailable" {
		t.Fatalf("budget timeout without session = code %d err=%v %+v", observed.code, observed.err, observed.response)
	}
}

func TestBudgetTimeoutFailsClosedOnInvalidSessionEvidence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		damage func(*testing.T, *rebootFixture)
	}{
		{name: "malformed current reference", damage: func(t *testing.T, fixture *rebootFixture) {
			testfile.Write(t, filepath.Join(fixture.td.Dir, "provider.ref.json"), []byte("{"))
		}},
		{name: "mismatched current reference", damage: func(t *testing.T, fixture *rebootFixture) { rebootidentity.Mismatch(t, fixture.td, &fixture.req) }},
		{name: "mismatched predecessor", damage: func(t *testing.T, fixture *rebootFixture) {
			fixture.req.TaskID = strings.Repeat("e", 32)
		}},
		{name: "missing prepared metadata", damage: func(t *testing.T, fixture *rebootFixture) {
			if err := os.Remove(filepath.Join(fixture.td.Dir, "meta.json")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
			rebootstop.Record(t, fixture.td, "budget", "budget")
			tc.damage(t, fixture)
			offer, err := taskofferread.ObserveTimeoutContinuation(fixture.root, fixture.td, &fixture.req, &fixture.meta, nativecatalog.New())
			if err == nil || offer != nil {
				t.Fatalf("invalid session evidence produced offer=%+v err=%v, want closed refusal", offer, err)
			}
		})
	}
}

func TestCancellationProjectionNeverOverridesOutcome(t *testing.T) {
	id := strings.Repeat("a", 32)
	cancelled := func(cause resumption.ContinuationCause) *resumption.ContinuationOffer {
		return &resumption.ContinuationOffer{Cause: cause, PredecessorID: id, Mode: "native", Reason: "task was cancelled by the user", Cancelled: true}
	}
	cases := []struct {
		name     string
		cause    resumption.ContinuationCause
		outcome  *taskoutcome.OutcomeRecord
		wantCode string
	}{
		{name: "timed out without outcome", cause: resumption.ContinuationTimedOut, wantCode: "task_cancelled"},
		{name: "interrupted without outcome", cause: resumption.ContinuationInterrupted, wantCode: "task_interrupted"},
		{name: "timed out over committed outcome", cause: resumption.ContinuationTimedOut, outcome: &taskoutcome.OutcomeRecord{Verdict: task.VerdictCommitted}},
		{name: "timed out over rejected outcome", cause: resumption.ContinuationTimedOut, outcome: &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := controlresponse.Envelope{Command: "collect", Outcome: tc.outcome}
			continuationview.Offer(&response, "/tmp/state", cancelled(tc.cause))
			if tc.wantCode == "" {
				if response.Failure != nil {
					t.Fatalf("cancellation replaced authoritative outcome with failure %+v", response.Failure)
				}
				return
			}
			failure := response.Failure
			if failure == nil || failure.Code != tc.wantCode || failure.Stage != "collect" || failure.NextAction != "stop_and_report" || response.Status != string(tc.cause) {
				t.Fatalf("status=%q failure=%+v, want %s/stop_and_report", response.Status, failure, tc.wantCode)
			}
		})
	}
}

// The pure timeout policy carries the typed session source through its
// boundary instead of collapsing it to "observed".
func TestTimeoutContinuationPreservesTypedSessionSource(t *testing.T) {
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	request := &taskspec.TaskRecord{TaskID: strings.Repeat("a", 32), Provider: "pi:json"}
	for _, source := range []tasksessionref.ContinuationSessionSource{tasksessionref.ContinuationSessionObserved, tasksessionref.ContinuationSessionRecordedInput} {
		offer := resumption.TimeoutContinuation(request, records, nativecatalog.New(), source, "/usr/bin/delegate-run", "/usr/bin/delegate-run", nil, true, true)
		if offer == nil || !offer.Resumable || offer.SessionSource != source {
			t.Fatalf("offer for %q = %+v, want resumable with the same source", source, offer)
		}
	}
	if offer := resumption.TimeoutContinuation(request, records, nativecatalog.New(), "", "/usr/bin/delegate-run", "/usr/bin/delegate-run", nil, true, true); offer == nil || offer.Resumable || offer.SessionSource != "" {
		t.Fatalf("offer without a session = %+v, want unavailable", offer)
	}
}

// A user stop may suppress only a derived offer. When the session evidence
// refuses the offer, a corrupt stop request must not mask that authoritative
// identity refusal; an eligible offer still reports the unreadable stop.
func TestCorruptCancellationNeverMasksSessionRefusal(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mismatched   bool
		wantIdentity bool
	}{
		{name: "eligible offer reports unreadable cancellation"},
		{name: "mismatched session stays authoritative", mismatched: true, wantIdentity: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
			id := strings.Repeat("c", 32)
			rebootstop.Record(t, fixture.td, id, "user")
			records, err := taskofferread.ReadTimeoutRecords(fixture.td)
			if err != nil || len(records) != 1 {
				t.Fatalf("user stop records = %+v err=%v", records, err)
			}
			if tc.mismatched {
				rebootidentity.Mismatch(t, fixture.td, &fixture.req)
			}
			if err = os.WriteFile(filepath.Join(fixture.td.Dir, "stop", id+".request.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, readErr := fixture.td.UserStopRequestedContext(t.Context()); readErr == nil {
				t.Fatal("fixture stop request is still readable")
			}
			offer, err := taskofferread.ObserveTimeoutContinuationWithRecords(fixture.root, fixture.td, &fixture.req, &fixture.meta, records, nativecatalog.New())
			if offer != nil || err == nil || errors.Is(err, taskfault.ErrIdentityMismatch) != tc.wantIdentity {
				t.Fatalf("offer=%+v err=%v, want no offer and identity mismatch=%t", offer, err, tc.wantIdentity)
			}
		})
	}
}

// supervisorStatusGate holds observation after a successful status command
// Start. Its existing owner keeps Wait custody while the caller has Pending;
// cleanup releases and joins the observer, then waits for the held command's
// own completion event so its child has exited before the clients close.
type supervisorStatusGate struct {
	hold      int
	held      chan struct{}
	release   chan struct{}
	returned  chan struct{}
	completed chan struct{}

	mu       sync.Mutex
	seen     int
	heldID   string
	released sync.Once
}

func newSupervisorStatusGate(t *testing.T, hold int) *supervisorStatusGate {
	t.Helper()
	gate := &supervisorStatusGate{hold: hold, held: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{}), completed: make(chan struct{})}
	t.Cleanup(func() {
		gate.open()
		select {
		case <-gate.held:
		default:
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		queuewindow.Wait(t, ctx, gate.returned, "held supervisor status")
		queuewindow.Wait(t, ctx, gate.completed, "held supervisor status completion")
	})
	return gate
}

func (g *supervisorStatusGate) observe(event queueprotocol.CommandEvent) {
	if !historicalcommand.Contains(event.Argv, "status", "--json") {
		return
	}
	switch event.Stage {
	case "started":
		g.holdStarted(event.CommandID)
	case "completed":
		g.mu.Lock()
		heldCompleted := g.heldID != "" && event.CommandID == g.heldID
		g.mu.Unlock()
		if heldCompleted {
			close(g.completed)
		}
	}
}

func (g *supervisorStatusGate) holdStarted(commandID string) {
	g.mu.Lock()
	g.seen++
	current := g.seen
	if current == g.hold {
		g.heldID = commandID
	}
	g.mu.Unlock()
	if current != g.hold {
		return
	}
	defer close(g.returned)
	close(g.held)
	<-g.release
}

func (g *supervisorStatusGate) open() { g.released.Do(func() { close(g.release) }) }

// requireStillHeld proves the gated supervisor command was in flight when the
// public command returned.
func (g *supervisorStatusGate) requireStillHeld(t *testing.T) {
	t.Helper()
	select {
	case <-g.held:
	default:
		t.Fatal("the supervisor task observation never reached the gate")
	}
	select {
	case <-g.returned:
		t.Fatal("the gated supervisor command completed before the public command returned")
	default:
	}
}

// requireInterruptedWithPendingSupervisor checks the allowed combination: a
// safely derived interruption offer beside an independent, unfinished
// supervisor-command observation. Pending publication is a different state.
func requireInterruptedWithPendingSupervisor(t *testing.T, fixture *rebootFixture, response controlresponse.Envelope) {
	t.Helper()
	if response.Status != "interrupted" || response.Pending == nil || response.Pending.Kind != string(taskprojected.PendingSupervisor) || response.Outcome != nil || response.Payload != nil {
		t.Fatalf("%s = status %q pending=%+v outcome=%+v, want interrupted with pending supervisor-command", response.Command, response.Status, response.Pending, response.Outcome)
	}
	interruptproof.Continuation(t, fixture.req.TaskID, response, "observed", true)
	failure := response.Failure
	if failure == nil || failure.Code != "task_interrupted" || failure.Stage != response.Command || failure.NextAction != "continue_task" {
		t.Fatalf("%s failure = %+v, want task_interrupted/continue_task", response.Command, failure)
	}
}

// A budget stop that still needs supervisor observation makes a watched
// collect reconcile the queue. The task observation is held past the watch
// boundary, so it stays an unfinished supervisor command while the closed
// lifetime independently proves the interruption.
func TestCollectInterruptionCoexistsWithPendingSupervisorCommand(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	// Only the observer client transfers pending work; gate cleanup releases
	// and joins it before the original component owner closes its clients.
	fixture.options.WaitForPendingClose = false
	prepareWarmPendingSupervisor(t, fixture)
	permit, err := fixture.td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	// Watched collect probes saved-client readiness first, then observes the
	// task. Hold the second status; readiness faults are a separate contract.
	gate := newSupervisorStatusGate(t, 2)
	fixture.options.Observer = gate.observe

	var stdout, stderr bytes.Buffer
	code := Run([]string{"collect", fixture.req.TaskID, "--root", fixture.root, "--watch", "2s", "--json"}, &stdout, &stderr, rebootDependencies(t, fixture))
	gate.requireStillHeld(t)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	if code != 1 {
		t.Fatalf("collect exit = %d %+v, want operational interruption 1", code, response)
	}
	requireInterruptedWithPendingSupervisor(t, fixture, response)
}

// Public status maps pure supervisor uncertainty to exit zero. Its private
// status observation is bounded by a fixed 30-second window, so the test runs
// the real status command in a synctest bubble. The gate holds the task
// observation unfinished; once the window expires in fake time, status
// reports the in-flight command beside the durable interruption offer.
func TestStatusInterruptionCoexistsWithPendingSupervisorCommand(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	// Only the observer client transfers pending work; gate cleanup releases
	// and joins it before the original component owner closes its clients.
	fixture.options.WaitForPendingClose = false
	prepareWarmPendingSupervisor(t, fixture)
	synctest.Test(t, func(t *testing.T) {
		// The proven warm preparation performs no status command.
		gate := newSupervisorStatusGate(t, 1)
		fixture.options.Observer = gate.observe

		code, response := runRebootStatusJSON(t, fixture)
		gate.requireStillHeld(t)
		if code != 0 || !strings.Contains(response.Error, queueprotocol.ErrInFlight.Error()) {
			t.Fatalf("status = code %d error=%q, want exit 0 retaining %q", code, response.Error, queueprotocol.ErrInFlight)
		}
		requireInterruptedWithPendingSupervisor(t, fixture, response)
	})
}

// This setup proves the endpoint-only preparation before the observer can hold
// a command. Its listener cleanup runs before the component's daemon cleanup.
func prepareWarmPendingSupervisor(t *testing.T, fixture *rebootFixture) {
	t.Helper()
	probefixture.ListenSupervisorProbeTestEndpoint(t, fixture.predecessor.Endpoint)
	before, err := os.ReadFile(fixture.commandLog)
	if err != nil {
		t.Fatal(err)
	}
	client, probeErr := supervisorprivateadmission.ProbePrivateAdmissionSupervisor(t.Context(), fixture.store, "", "", fixture.dependencies().SupervisorOptions)
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if probeErr != nil || client == nil {
		t.Fatalf("pending observation requires a warm supervisor: client=%v err=%v", client, probeErr)
	}
	after, err := os.ReadFile(fixture.commandLog)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("warm preparation issued a control command: before=%q after=%q", before, after)
	}
}

// These tests drive the public collect --watch consumer over a sealed,
// unpublished, budget-terminated task. Its predicate port is reachable, so a
// scripted interpreter marks the pass boundaries: every Evaluate call is one
// collection pass, and a durable user stop written inside the second call is
// committed after the first pass derived its offer.

const (
	watchStopTaskID  = "d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1"
	watchStopRunner  = "/usr/bin/delegate-run"
	watchStopSession = "watch-session"
)

var errInjectedWatchFault = errors.New("injected collection fault")

// scriptedInterpreter returns the fixture interpretation, which is always
// valid, joined with the scripted error of its call. Calls are synchronous with
// the collecting goroutine, so they need no locking.
type scriptedInterpreter struct {
	inner  predicate.Interpreter
	script func(call int) error
	calls  int
}

func (i *scriptedInterpreter) Reference() predicateref.PredicateRef { return i.inner.Reference() }

func (i *scriptedInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	i.calls++
	interpretation, err := i.inner.Evaluate(input, raw, out)
	return interpretation, errors.Join(err, i.script(i.calls))
}

// watchStopFixture is a sealed task whose provider turn ended by a terminated
// budget stop, with the identity, runner, and launch environment a successor
// needs. Nothing is published yet.
type watchStopFixture struct {
	root    string
	deps    Dependencies
	storeID string
}

func newWatchStopFixture(t *testing.T, script func(call int) error) (*watchStopFixture, *scriptedInterpreter) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("watch stop")
	req := taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: watchStopTaskID, Provider: "fixture:test", Mode: "read-only", CanonicalCwd: workspace, RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}, BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	digest := taskdigest.ComputeSHA256([]byte("watch-stop"))
	supervisor := supervisorref.SupervisorRef{ClientExecutable: "/tmp/app-pueue", ClientSHA256: digest, ResolvedConfigSHA256: digest, ConfigPath: "/tmp/app-pueue.yml", ConfigDigest: digest, Endpoint: "unix:/tmp/app-pueue.sock", ObservedVersion: pueuefixture.FixtureVersion}
	meta := taskmeta.NewMeta(req, fixtureturn.ExecutionProfile(&req, "/usr/bin/true", nil), supervisor, watchStopRunner, metarecord.RunnerOwnershipCustom, "watch-stop-test")
	meta.Environment, meta.EnvironmentRecorded = []string{"LANG=C"}, true
	td, err := store.CreateTask(req.TaskID, &req, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	sealWatchStopTask(t, td, req.Provider)
	timeoutproof.Seed(t, td)

	interpreter := &scriptedInterpreter{inner: predicate.FixtureV1(), script: script}
	registry, err := predicate.New(interpreter)
	if err != nil {
		t.Fatal(err)
	}
	deps := fixtureContinuationDependencies(t, nil, "")
	deps.PredicateRegistry = func() predicate.Registry { return registry }
	fixture := &watchStopFixture{root: root, deps: deps, storeID: req.TaskID}
	fixture.requireResumableOffer(t, td)
	return fixture, interpreter
}

func sealWatchStopTask(t *testing.T, td *taskdir.TaskDir, provider string) {
	t.Helper()
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: provider, ConversationID: watchStopSession}); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
}

// requireResumableOffer proves the canonical observer offers a continuation
// before any user stop exists, so a later non-resumable result is a change.
func (f *watchStopFixture) requireResumableOffer(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	req, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	offer, err := taskofferread.ObserveTimeoutContinuation(f.root, td, req, meta, f.deps.Catalog)
	if err != nil || offer == nil || offer.Cause != resumption.ContinuationTimedOut || !offer.Resumable || offer.SessionSource != tasksessionref.ContinuationSessionObserved {
		t.Fatalf("initial offer = %+v err=%v, want resumable observed timed_out", offer, err)
	}
}

// commitUserStop writes the durable user stop through a separately opened
// production store, as another process running stop would.
func (f *watchStopFixture) commitUserStop() (resultErr error) {
	store, err := taskdir.OpenStoreWithPredicates(f.root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	td, err := store.OpenTask(f.storeID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	permit, err := td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
	if err != nil {
		return err
	}
	return errors.Join(permit.Consume(), permit.Release())
}

func (f *watchStopFixture) requireUserStopDurable(t *testing.T) {
	t.Helper()
	store, err := taskdir.OpenStoreWithPredicates(f.root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	td, err := store.OpenTask(f.storeID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if stopped, stopErr := td.UserStopRequestedContext(t.Context()); stopErr != nil || !stopped {
		t.Fatalf("durable user stop = %t err=%v, want recorded", stopped, stopErr)
	}
}

// collectWatch runs the public command with a finite watch. Fake time makes
// the polling waits instantaneous; the interpreter script owns ordering.
func (f *watchStopFixture) collectWatch(t *testing.T) (int, controlresponse.Envelope) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := Run([]string{"--root", f.root, "collect", f.storeID, "--watch", "2s", "--json"}, &stdout, &stderr, f.deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal([]byte(stdout.String()), &response); err != nil {
		t.Fatalf("collect output %q: %v (stderr %q)", stdout.String(), err, stderr.String())
	}
	return code, response
}

// stopAfterFirstPass lets pass one derive its offer, commits the user stop in
// pass two, and keeps publication pending until the script's release call.
func stopAfterFirstPass(t *testing.T, fixture func() *watchStopFixture, publishAt int) func(call int) error {
	return func(call int) error {
		if call == 2 {
			if err := fixture().commitUserStop(); err != nil {
				t.Errorf("commit user stop: %v", err)
			}
		}
		if publishAt > 0 && call >= publishAt {
			return nil
		}
		return task.ErrLockBusy
	}
}

// requireCancelledPendingCollect checks the wire after a user stop landed
// mid-watch: the stale resumable offer is gone and the task is still pending.
func requireCancelledPendingCollect(t *testing.T, code int, response controlresponse.Envelope) {
	t.Helper()
	continuation := response.Continuation
	if continuation == nil || continuation.Resumable || continuation.ContinueCommand != "" || continuation.Reason != "task was cancelled by the user" {
		t.Fatalf("stale offer survived the user stop: %+v", continuation)
	}
	if code != 3 || response.Status != "timed_out" || response.Pending == nil || response.Pending.Kind != "publication" || response.Outcome != nil || response.Error != "" {
		t.Fatalf("collect = code %d %+v, want pending publication timed_out", code, response)
	}
	failure := response.Failure
	if failure == nil || failure.Code != "task_cancelled" || failure.Stage != "collect" || failure.NextAction != "stop_and_report" {
		t.Fatalf("failure = %+v, want task_cancelled/stop_and_report", failure)
	}
}

func TestCollectWatchReevaluatesOfferAfterUserStopInSameWatch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var fixture *watchStopFixture
		fixture, interpreter := newWatchStopFixture(t, stopAfterFirstPass(t, func() *watchStopFixture { return fixture }, 0))
		code, response := fixture.collectWatch(t)

		if interpreter.calls < 2 {
			t.Fatalf("interpreter calls = %d, want at least two collection passes", interpreter.calls)
		}
		fixture.requireUserStopDurable(t)
		requireCancelledPendingCollect(t, code, response)
	})
}

func TestCollectWatchConcreteFaultAfterOfferCarriesNoContinuation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture, interpreter := newWatchStopFixture(t, func(call int) error {
			if call == 2 {
				return errors.Join(task.ErrLockBusy, errInjectedWatchFault)
			}
			return task.ErrLockBusy
		})
		code, response := fixture.collectWatch(t)

		if interpreter.calls != 2 {
			t.Fatalf("interpreter calls = %d, want the concrete fault to end the second pass", interpreter.calls)
		}
		if code != 1 || response.Error == "" || response.Continuation != nil || response.Status == "timed_out" || response.Outcome != nil {
			t.Fatalf("collect = code %d %+v, want operational error without an earlier pass's offer", code, response)
		}
		if response.Failure != nil && response.Failure.NextAction == "continue_task" {
			t.Fatalf("operational error advertised continue_task: %+v", response.Failure)
		}
	})
}

func TestCollectWatchPublicationAfterUserStopHasNoCancellationFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var fixture *watchStopFixture
		fixture, interpreter := newWatchStopFixture(t, stopAfterFirstPass(t, func() *watchStopFixture { return fixture }, 3))
		code, response := fixture.collectWatch(t)

		if interpreter.calls != 3 {
			t.Fatalf("interpreter calls = %d, want publication on the third pass", interpreter.calls)
		}
		fixture.requireUserStopDurable(t)
		if code != 0 || response.Publication != task.PublicationCommitted.String() || response.Outcome == nil || response.Pending != nil {
			t.Fatalf("collect = code %d %+v, want committed outcome", code, response)
		}
		if response.Failure != nil {
			t.Fatalf("earlier pass's cancellation failure survived publication: %+v", response.Failure)
		}
		if response.Continuation != nil && response.Continuation.Resumable {
			t.Fatalf("cancelled task advertised resumption: %+v", response.Continuation)
		}
	})
}
