package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	tasksuccessorrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestCurrentReadQueueDeadlinePreservesAuthorizedFacts(t *testing.T) {
	for _, attributed := range []bool{false, true} {
		t.Run(map[bool]string{false: "root", true: "attributed"}[attributed], func(t *testing.T) {
			for _, mode := range []string{"refresh_deadline", "short_parent", "caller_cancel", "total_budget_during_cleanup", "root_replaced"} {
				t.Run(mode, func(t *testing.T) { checkCurrentReadDeadline(t, attributed, mode) })
			}
		})
	}
}

func TestCurrentReadPresentReplacementRootWithholdsFacts(t *testing.T) {
	for _, attributed := range []bool{false, true} {
		t.Run(map[bool]string{false: "root", true: "attributed"}[attributed], func(t *testing.T) {
			checkCurrentReadPresentReplacement(t, attributed)
		})
	}
}

func checkCurrentReadPresentReplacement(t *testing.T, attributed bool) {
	t.Helper()
	f, deps, outcome := currentReadDeadlineFixture(t, attributed)
	replacement := prepareCurrentReadReplacement(t, f)
	gate := newCurrentReadQueueGate()
	deps.SupervisorOptions.Observer = gate.observe
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	arguments := currentReadDeadlineArguments(t, f, attributed)
	call := startCurrentReadDeadlineCall(t, ctx, arguments, deps, gate)
	call.waitForQueue(t, gate, time.After(hanglimit.Duration))
	replacement.swap(t)
	// This is an existing, valid different root before the queued observation
	// is allowed to finish. Absence and deadline expiry are not the oracle.
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), f.Store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observedID := reader.RootID()
	if err = reader.Close(); err != nil {
		t.Fatal(err)
	}
	if observedID != replacement.id || observedID == f.Store.RootID {
		t.Fatalf("replacement root identity was not independently validated: %s", observedID)
	}
	gate.release()
	result := call.wait(t)
	if !errors.Is(result.err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("present replacement did not fail current identity validation: %v", result.err)
	}
	assertCurrentReadDeadlineResponse(t, result, arguments, outcome, "present_root_replacement")
}

type currentReadRootReplacement struct {
	original, moved, staged string
	id                      string
	originalInfo, newInfo   os.FileInfo
	oldMoved, newMoved      bool
}

func prepareCurrentReadReplacement(t *testing.T, f *connectorFixture) *currentReadRootReplacement {
	t.Helper()
	r := &currentReadRootReplacement{original: f.Store.Root, moved: f.Store.Root + "-moved", staged: filepath.Join(t.TempDir(), "replacement")}
	var err error
	r.originalInfo, err = os.Stat(r.original)
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.InitStoreWithPredicatesContext(t.Context(), r.staged, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	r.id = store.RootID
	err = errors.Join(store.EnableConnectorContext(t.Context(), true), store.Close())
	if err != nil {
		t.Fatal(err)
	}
	r.newInfo, err = os.Stat(r.staged)
	if err != nil {
		t.Fatal(err)
	}
	if r.id == f.Store.RootID || os.SameFile(r.originalInfo, r.newInfo) {
		t.Fatal("replacement fixture did not create an independent Native root")
	}
	// Registered before the command owner: its queue/caller joins run first.
	// Restore both owned roots before either fixture's ordinary cleanup.
	t.Cleanup(func() { r.restore(t) })
	return r
}

func (r *currentReadRootReplacement) swap(t *testing.T) {
	t.Helper()
	if err := os.Rename(r.original, r.moved); err != nil {
		t.Fatal(err)
	}
	r.oldMoved = true
	if err := os.Rename(r.staged, r.original); err != nil {
		t.Fatal(err)
	}
	r.newMoved = true
	info, err := os.Stat(r.original)
	if err != nil || !os.SameFile(info, r.newInfo) {
		t.Fatalf("new root did not occupy the same selected path: %v", err)
	}
}

func (r *currentReadRootReplacement) restore(t *testing.T) {
	t.Helper()
	if r.newMoved {
		info, err := os.Stat(r.original)
		if err != nil || !os.SameFile(info, r.newInfo) {
			t.Errorf("cannot restore changed replacement root paths %s and %s: %v", r.original, r.staged, err)
			return
		}
		if err = os.Rename(r.original, r.staged); err != nil {
			t.Error(err)
			return
		}
	}
	if r.oldMoved {
		info, err := os.Stat(r.moved)
		if err != nil || !os.SameFile(info, r.originalInfo) {
			t.Errorf("cannot restore changed original root %s: %v", r.moved, err)
			return
		}
		if err = os.Rename(r.moved, r.original); err != nil {
			t.Error(err)
		}
	}
}

// The existing fixture runs only a literal Pueue status client. Its completed
// response is held at the existing ownership boundary; no provider is launched.
type currentReadQueueGate struct {
	entered  chan queueprotocol.CommandEvent
	released chan struct{}
	enter    sync.Once
	release  func()
}

func newCurrentReadQueueGate() *currentReadQueueGate {
	g := &currentReadQueueGate{entered: make(chan queueprotocol.CommandEvent, 1), released: make(chan struct{})}
	g.release = sync.OnceFunc(func() { close(g.released) })
	return g
}

func (g *currentReadQueueGate) observe(event queueprotocol.CommandEvent) {
	if event.Stage == "completed" && slices.Contains(event.Argv, "status") {
		g.enter.Do(func() {
			g.entered <- event
			<-g.released
		})
	}
}

type currentReadDeadlineCall struct {
	done   chan commandResult
	result commandResult
	joined bool
}

func startCurrentReadDeadlineCall(t *testing.T, ctx context.Context, a Arguments, deps Dependencies, gate *currentReadQueueGate) *currentReadDeadlineCall {
	t.Helper()
	call := &currentReadDeadlineCall{done: make(chan commandResult, 1)}
	t.Cleanup(func() {
		gate.release()
		if !call.joined {
			call.wait(t)
		}
		joinCurrentReadPending(t, call.result.err)
	})
	go func() {
		if a.Command == "status" {
			call.done <- runCommandContext(ctx, a, deps)
		} else {
			call.done <- taskReadCommandContext(ctx, a, deps)
		}
	}()
	return call
}

func (call *currentReadDeadlineCall) waitForQueue(t *testing.T, gate *currentReadQueueGate, watchdog <-chan time.Time) {
	t.Helper()
	select {
	case event := <-gate.entered:
		if event.PID <= 0 || event.ExitCode != 0 {
			t.Fatalf("queue status did not complete successfully: pid=%d exit=%d", event.PID, event.ExitCode)
		}
		// If both are ready, a late completion cannot hide a missed bound.
		select {
		case <-watchdog:
		default:
			return
		}
	case call.result = <-call.done:
		call.joined = true
		t.Fatalf("current read did not reach actual queue completion: %v", call.result.err)
	case <-watchdog:
	}
	t.Fatal("current read did not reach queue ownership gate")
}

func (call *currentReadDeadlineCall) wait(t *testing.T) commandResult {
	t.Helper()
	select {
	case call.result = <-call.done:
		call.joined = true
	case <-time.After(hanglimit.Duration):
		t.Fatal("current read caller did not join; retained fixture ownership")
	}
	return call.result
}

func checkCurrentReadDeadline(t *testing.T, attributed bool, mode string) {
	t.Helper()
	f, deps, outcome := currentReadDeadlineFixture(t, attributed)
	queueWait := currentReadQueueWait(mode)
	// Real process I/O can suspend synctest's clock. Bound the wait for
	// status completion outside the bubble. After the gate only virtual
	// timers participate in the positive cases' deadline ordering.
	watchdog := time.NewTimer(hanglimit.Duration)
	defer watchdog.Stop()
	run := func(t *testing.T) {
		t.Helper()
		gate := newCurrentReadQueueGate()
		deps.SupervisorOptions.Observer = gate.observe
		deps.SupervisorOptions.WaitForPendingClose = mode == "total_budget_during_cleanup"
		parentBudget := 10 * time.Second
		if mode == "short_parent" || mode == "total_budget_during_cleanup" {
			parentBudget = 2 * time.Second
		}
		started := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), parentBudget)
		defer cancel()
		arguments := currentReadDeadlineArguments(t, f, attributed)
		before := taskfiles.Snapshot(t, f.Task.Dir)
		call := startCurrentReadDeadlineCall(t, ctx, arguments, deps, gate)
		call.waitForQueue(t, gate, watchdog.C)
		if queueWait != 0 && !time.Now().Equal(started) {
			t.Fatal("test clock advanced before the real status command completed")
		}
		changeCurrentReadAuthority(t, f, mode, cancel)
		if mode == "total_budget_during_cleanup" {
			<-ctx.Done()
			// Done closes before the command's derived context is canceled;
			// cancel returns only after it is.
			cancel()
			gate.release()
		}
		result := call.wait(t)
		if queueWait != 0 {
			assertCurrentReadQueueWait(t, ctx, result.err, started, queueWait)
		}
		assertCurrentReadDeadlineResponse(t, result, arguments, outcome, mode)
		if mode != "root_replaced" && !reflect.DeepEqual(before, taskfiles.Snapshot(t, f.Task.Dir)) {
			t.Fatal("current read changed canonical accepted task evidence")
		}
	}
	// Only the positive cases require the final guard to run between two
	// deadlines. A stalled host can otherwise expire both timers together.
	if queueWait != 0 {
		synctest.Test(t, run)
	} else {
		run(t)
	}
}

func currentReadQueueWait(mode string) time.Duration {
	switch mode {
	case "refresh_deadline":
		return 4 * time.Second // Five-second control budget, one second reserved.
	case "short_parent":
		return 1500 * time.Millisecond // Two-second caller budget, a quarter reserved.
	}
	return 0
}

func assertCurrentReadQueueWait(t *testing.T, ctx context.Context, err error, started time.Time, queueWait time.Duration) {
	t.Helper()
	var pending *pueue.InFlightError
	if !errors.As(err, &pending) || pending.Pending == nil || !errors.Is(pending.CallerCause(), context.DeadlineExceeded) {
		t.Fatalf("completed status was not held until the queue deadline: %v", err)
	}
	if elapsed := time.Since(started); elapsed != queueWait || ctx.Err() != nil {
		t.Fatalf("queue returned after %s, want %s with a live parent: %v", elapsed, queueWait, ctx.Err())
	}
}

func changeCurrentReadAuthority(t *testing.T, f *connectorFixture, mode string, cancel context.CancelFunc) {
	t.Helper()
	if mode == "caller_cancel" {
		cancel()
	}
	if mode == "root_replaced" {
		moved := f.Store.Root + "-moved"
		if err := os.Rename(f.Store.Root, moved); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Rename(moved, f.Store.Root); err != nil {
				t.Error(err)
			}
		})
	}
}

func assertCurrentReadDeadlineResponse(t *testing.T, result commandResult, a Arguments, outcome *taskoutcome.OutcomeRecord, mode string) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	code := presentCommandResult(a, result, &output, &diagnostic)
	var response controlresponse.Envelope
	if err := readresponse.Decode(output.Bytes(), &response); err != nil {
		t.Fatalf("current error envelope: %v output=%s", err, output.Bytes())
	}
	if code == 0 || response.Failure == nil {
		t.Fatalf("queue timeout became successful observation: %+v exit=%d", response, code)
	}
	if mode == "refresh_deadline" || mode == "short_parent" {
		assertAcceptedCurrentReadFacts(t, response, outcome)
	} else if response.TaskObservation != nil || response.Outcome != nil || response.EvidenceSHA256 != "" {
		t.Fatalf("expired or replaced authority released accepted facts: %+v", response)
	}
}

func assertAcceptedCurrentReadFacts(t *testing.T, response controlresponse.Envelope, outcome *taskoutcome.OutcomeRecord) {
	t.Helper()
	if response.Failure.Code != "supervisor_observation_timeout" || response.TaskObservation == nil || response.TaskObservation.ObservedAt == "" || response.Outcome == nil || response.Outcome.EvidenceSHA256 != outcome.EvidenceSHA256 || response.Publication != "committed" || response.TaskObservation.Closure.State != "unproven" {
		t.Fatalf("authorized queue deadline erased accepted facts or fabricated closure: %+v", response)
	}
}

func joinCurrentReadPending(t *testing.T, cause error) {
	t.Helper()
	var pending *pueue.InFlightError
	if !errors.As(cause, &pending) || pending.Pending == nil {
		return
	}
	select {
	case <-pending.Pending.Done():
	case <-time.After(hanglimit.Duration):
		t.Error("fixture's already-completed status did not finish its owned publication")
	}
}

func currentReadDeadlineArguments(t *testing.T, f *connectorFixture, attributed bool) Arguments {
	t.Helper()
	args := []string{"task-read", "status", f.Request.TaskID, "--root", f.Store.Root, "--expected-root", f.RootToken, "--control-timeout", "5s", "--json"}
	if attributed {
		args = []string{"status", f.Request.TaskID, "--observe-only", "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--expected-origin", "-", "--control-timeout", "5s", "--json"}
	}
	a, err := ParseArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func currentReadDeadlineFixture(t *testing.T, attributed bool) (*connectorFixture, Dependencies, *taskoutcome.OutcomeRecord) {
	t.Helper()
	f := bindConnectorFixture(connectorfixture.Open(t))
	queue := newRunnerRefreshFixture(t)
	request, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID, meta.TaskID = strings.Repeat("9", 32), strings.Repeat("9", 32)
	if !attributed {
		request.Origin, request.ConnectorContext = nil, nil
	}
	meta.SupervisorConfig, meta.Environment, meta.EnvironmentRecorded = queue.supervisor.Binding(), queue.environment, true
	td, err := f.Store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.Task, f.Request = td, request
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	recordRunnerSupervisorReceipt(t, &runnerRefreshFixture{td: td}, 7)
	runnerqueue.Running(t, filepath.Join(queue.base, "status.json"), f.Store.RootID, request.TaskID, 7)
	outcome := connectorfixture.Commit(t, f.Task, "accepted answer before queue refresh")
	origin, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	deps := f.deps.normalized()
	deps.Input = bytes.NewReader(origin)
	deps.SupervisorOptions = pueue.Options{Environment: queue.environment, ObservationTimeout: 10 * time.Second}
	return f, deps, outcome
}

func TestDispatchParsesIndependentNativeTimeout(t *testing.T) {
	parsed, err := ParseArguments([]string{"dispatch", "--provider", "antigravity:print", "--brief", "/brief", "--cwd", "/workspace", "--permission", "workspace-write", "--budget", "2m", "--native-timeout", "3s", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Config.NativeTimeout != "3s" || parsed.Config.Budget != "2m" {
		t.Fatalf("timeout flags changed: %+v", parsed.Config)
	}
}

func TestContinuationBudgetClampsInheritedNativeTimeout(t *testing.T) {
	predecessor := &taskspec.TaskRecord{
		TaskID:          "predecessor",
		Provider:        "antigravity:print",
		CanonicalCwd:    "/workspace",
		RequestedConfig: taskrequest.TaskConfig{Budget: "10m", NativeTimeout: "10m"},
	}
	args, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), "/state", predecessor, nil, []byte("follow-up"))
	if err != nil {
		t.Fatal(err)
	}
	if args.Config.NativeTimeout != "1m0s" {
		t.Fatalf("inherited native timeout=%q, want clamped budget", args.Config.NativeTimeout)
	}
}
