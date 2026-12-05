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
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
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
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	arguments := currentReadDeadlineArguments(t, f, attributed)
	call := startCurrentReadDeadlineCall(t, ctx, arguments, deps, gate)
	call.waitForQueue(t, gate)
	replacement.swap(t)
	// This is an existing, valid different root before the queued observation
	// is allowed to finish. Absence and deadline expiry are not the oracle.
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), f.store.Root, predicate.Default())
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
	if observedID != replacement.id || observedID == f.store.RootID {
		t.Fatalf("replacement root identity was not independently validated: %s", observedID)
	}
	gate.release()
	result := call.wait(t)
	if !errors.Is(result.err, task.ErrIdentityMismatch) {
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
	r := &currentReadRootReplacement{original: f.store.Root, moved: f.store.Root + "-moved", staged: filepath.Join(t.TempDir(), "replacement")}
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
	if r.id == f.store.RootID || os.SameFile(r.originalInfo, r.newInfo) {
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
	entered, released, completed chan struct{}
	enter, release               func()
}

func newCurrentReadQueueGate() *currentReadQueueGate {
	g := &currentReadQueueGate{entered: make(chan struct{}), released: make(chan struct{}), completed: make(chan struct{})}
	g.enter = sync.OnceFunc(func() {
		close(g.entered)
		<-g.released
		close(g.completed)
	})
	g.release = sync.OnceFunc(func() { close(g.released) })
	return g
}

func (g *currentReadQueueGate) observe(event pueue.CommandEvent) {
	if event.Stage == "completed" && slices.Contains(event.Argv, "status") {
		g.enter()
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

func (call *currentReadDeadlineCall) waitForQueue(t *testing.T, gate *currentReadQueueGate) {
	t.Helper()
	select {
	case <-gate.entered:
	case call.result = <-call.done:
		call.joined = true
		t.Fatalf("current read did not reach actual queue completion: %v", call.result.err)
	case <-time.After(10 * time.Second):
		t.Fatal("current read did not reach queue ownership gate")
	}
}

func (call *currentReadDeadlineCall) wait(t *testing.T) commandResult {
	t.Helper()
	select {
	case call.result = <-call.done:
		call.joined = true
	case <-time.After(10 * time.Second):
		t.Fatal("current read caller did not join; retained fixture ownership")
	}
	return call.result
}

func checkCurrentReadDeadline(t *testing.T, attributed bool, mode string) {
	t.Helper()
	f, deps, outcome := currentReadDeadlineFixture(t, attributed)
	gate := newCurrentReadQueueGate()
	deps.SupervisorOptions.Observer = gate.observe
	deps.SupervisorOptions.WaitForPendingClose = mode == "total_budget_during_cleanup"
	parentBudget := 10 * time.Second
	if mode == "short_parent" || mode == "total_budget_during_cleanup" {
		parentBudget = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), parentBudget)
	defer cancel()
	arguments := currentReadDeadlineArguments(t, f, attributed)
	before := snapshotRebootTaskFiles(t, f.task.Dir)
	call := startCurrentReadDeadlineCall(t, ctx, arguments, deps, gate)
	call.waitForQueue(t, gate)
	changeCurrentReadAuthority(t, f, mode, cancel)
	if mode == "total_budget_during_cleanup" {
		<-ctx.Done()
		gate.release()
	}
	result := call.wait(t)
	assertCurrentReadDeadlineResponse(t, result, arguments, outcome, mode)
	if mode != "root_replaced" && !reflect.DeepEqual(before, snapshotRebootTaskFiles(t, f.task.Dir)) {
		t.Fatal("current read changed canonical accepted task evidence")
	}
}

func changeCurrentReadAuthority(t *testing.T, f *connectorFixture, mode string, cancel context.CancelFunc) {
	t.Helper()
	if mode == "caller_cancel" {
		cancel()
	}
	if mode == "root_replaced" {
		moved := f.store.Root + "-moved"
		if err := os.Rename(f.store.Root, moved); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Rename(moved, f.store.Root); err != nil {
				t.Error(err)
			}
		})
	}
}

func assertCurrentReadDeadlineResponse(t *testing.T, result commandResult, a Arguments, outcome *task.OutcomeRecord, mode string) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	code := presentCommandResult(a, result, &output, &diagnostic)
	var response Response
	if err := decodePublicReadResponse(output.Bytes(), &response); err != nil {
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

func assertAcceptedCurrentReadFacts(t *testing.T, response Response, outcome *task.OutcomeRecord) {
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
	case <-time.After(10 * time.Second):
		t.Error("fixture's already-completed status did not finish its owned publication")
	}
}

func currentReadDeadlineArguments(t *testing.T, f *connectorFixture, attributed bool) Arguments {
	t.Helper()
	args := []string{"task-read", "status", f.request.TaskID, "--root", f.store.Root, "--expected-root", f.rootToken, "--control-timeout", "5s", "--json"}
	if attributed {
		args = []string{"status", f.request.TaskID, "--observe-only", "--root", f.store.Root, "--expected-root", f.rootToken, "--expected-project", f.projectToken, "--expected-origin", "-", "--control-timeout", "5s", "--json"}
	}
	a, err := ParseArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func currentReadDeadlineFixture(t *testing.T, attributed bool) (*connectorFixture, Dependencies, *task.OutcomeRecord) {
	t.Helper()
	f := newConnectorFixture(t)
	queue := newRunnerRefreshFixture(t)
	request, meta, err := f.task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID, meta.TaskID = strings.Repeat("9", 32), strings.Repeat("9", 32)
	if !attributed {
		request.Origin, request.ConnectorContext = nil, nil
	}
	meta.SupervisorConfig, meta.Environment, meta.EnvironmentRecorded = queue.supervisor.Binding(), queue.environment, true
	td, err := f.store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.task, f.request = td, request
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	recordRunnerSupervisorReceipt(t, &runnerRefreshFixture{td: td}, 7)
	writeRunnerStatus(t, filepath.Join(queue.base, "status.json"), f.store.RootID, request.TaskID, 7)
	outcome := commitConnectorFixtureResult(t, f, "accepted answer before queue refresh")
	origin, err := task.MarshalCanonical(f.origin)
	if err != nil {
		t.Fatal(err)
	}
	deps := f.deps.normalized()
	deps.Input = bytes.NewReader(origin)
	deps.SupervisorOptions = pueue.Options{Environment: queue.environment, ObservationTimeout: 10 * time.Second}
	return f, deps, outcome
}
