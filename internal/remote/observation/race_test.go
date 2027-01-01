package observation_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

const (
	queuedReport    = `{"publication":"unknown","activity":{"state":"queued"}}`
	runningReport   = `{"publication":"pending","activity":{"state":"working"}}`
	waitingReport   = `{"publication":"pending","activity":{"state":"waiting_for_you"}}`
	timedOutReport  = `{"publication":"unknown","status":"timed_out","activity":{"state":"ended","reason":"timed_out"}}`
	committedReport = `{"publication":"committed","activity":{"state":"ended"}}`
	rejectedReport  = `{"publication":"rejected","activity":{"state":"ended"}}`
	// A steer answer names no publication, also for an ended task.
	steerReport = `{"publication":"unknown","activity":{"state":"ended"},"delivery":{}}`
)

// destination is one device. Each call reads its state when the call arrives.
type destination struct {
	mu    sync.Mutex
	state string
	calls []protocol.Request
}

func (d *destination) set(state string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state = state
}

func (d *destination) requests() []protocol.Request {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

func (d *destination) Call(_ context.Context, request protocol.Request) (protocol.Response, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, request)
	return report(d.state), nil
}

func report(state string) protocol.Response {
	response := remotetest.ResponseFor(protocol.Request{})
	response.Envelope = []byte(state)
	return response
}

type exchange func(context.Context, protocol.Request) (protocol.Response, error)

func (e exchange) Call(ctx context.Context, request protocol.Request) (protocol.Response, error) {
	return e(ctx, request)
}

// during runs one of meanwhile while each of the first calls is out. A long
// poll answers with the state after it, a delayed answer with the one before.
func (d *destination) during(longPoll bool, meanwhile ...func()) exchange {
	return func(ctx context.Context, request protocol.Request) (protocol.Response, error) {
		if len(meanwhile) == 0 {
			return d.Call(ctx, request)
		}
		run := meanwhile[0]
		meanwhile = meanwhile[1:]
		if longPoll {
			run()
			return d.Call(ctx, request)
		}
		response, err := d.Call(ctx, request)
		run()
		return response, err
	}
}

// observer is one Delegate process: it has its own store and reference.
func observer(t *testing.T, root string) *remote.Reference {
	t.Helper()
	reference, _ := openObserver(t, root)
	return reference
}

func openObserver(t *testing.T, root string) (*remote.Reference, *taskdir.Store) {
	t.Helper()
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := remote.OpenReference(t.Context(), store, remotetest.BriefIntent().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return reference, store
}

func referenceRoot(t *testing.T) (string, protocol.Intent) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	intent := remotetest.BriefIntent()
	intent.OriginRootID = store.RootID
	reference, err := remote.OpenReference(t.Context(), store, intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	saveErr := reference.SaveIntent(t.Context(), intent, []byte("hello"))
	for _, err = range []error{saveErr, reference.Close(), store.Close()} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return store.Root, intent
}

// observe runs one request and requires that its caller gets the answer to it.
func observe(t *testing.T, reference *remote.Reference, from exchange, operation protocol.Operation, want string, diagnostics ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	response, err := remote.Coordinator{Exchange: from}.Observe(ctx, reference, operation, 0, 0)
	if err != nil || string(response.Envelope) != want || !slices.Equal(response.Diagnostics, diagnostics) {
		t.Errorf("%s = %s %v, %v; want its own answer %s %v", operation, response.Envelope, response.Diagnostics, err, want, diagnostics)
	}
}

// One process holds a request open while another asks, is answered and keeps
// its answer. The state kept last is the one the task reached last.
func TestOverlappingAnswersKeepTheNewestState(t *testing.T) {
	for _, test := range []struct {
		name string
		// longPoll says that the held request reads the last state, after the
		// other one read the middle state. Otherwise it read the first state.
		longPoll            bool
		before, kept, after string
		held, want          string
		requests            int
	}{
		{"watch sees the time out", true, queuedReport, runningReport, timedOutReport, timedOutReport, timedOutReport, 3},
		{"watch sees the question", true, queuedReport, runningReport, waitingReport, waitingReport, waitingReport, 3},
		{"watch sees the answer to a question", true, queuedReport, waitingReport, runningReport, runningReport, runningReport, 3},
		{"watch sees the result", true, queuedReport, runningReport, committedReport, committedReport, committedReport, 2},
		{"late queued after running", false, queuedReport, runningReport, runningReport, queuedReport, runningReport, 3},
		{"late running after the time out", false, runningReport, timedOutReport, timedOutReport, runningReport, timedOutReport, 3},
		{"late running after the result", false, runningReport, committedReport, committedReport, runningReport, committedReport, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, intent := referenceRoot(t)
			held, other := observer(t, root), observer(t, root)
			device := &destination{state: test.before}
			observe(t, held, device.during(test.longPoll, func() {
				device.set(test.kept)
				observe(t, other, device.Call, protocol.Status, test.kept)
				device.set(test.after)
			}), protocol.Collect, test.held)
			requireNewest(t, root, intent, test.want)
			requests := device.requests()
			if len(requests) != test.requests {
				t.Fatalf("destination was asked %d times, want %d", len(requests), test.requests)
			}
			if last := requests[len(requests)-1]; test.requests == 3 && (last.Operation != protocol.Status || last.WatchNanos != 0) {
				t.Fatalf("unordered answers were settled by %s with watch %d; want a plain status", last.Operation, last.WatchNanos)
			}
		})
	}
}

// Another answer can be kept while the settling request is out as well.
func TestSettlingRequestThatOverlapsIsAskedAgain(t *testing.T) {
	root, intent := referenceRoot(t)
	held, other := observer(t, root), observer(t, root)
	device := &destination{state: queuedReport}
	overtakenBy := func(state string) func() {
		return func() {
			device.set(state)
			observe(t, other, device.Call, protocol.Status, state)
			device.set(timedOutReport)
		}
	}
	observe(t, held, device.during(true, overtakenBy(runningReport), overtakenBy(waitingReport)), protocol.Collect, timedOutReport)
	requireNewest(t, root, intent, timedOutReport)
}

// The settling request never costs the caller its own answer.
func TestFailedSettlingRequestIsOnlyADiagnostic(t *testing.T) {
	root, intent := referenceRoot(t)
	held, other := observer(t, root), observer(t, root)
	device := &destination{state: runningReport}
	poll := device.during(true, func() {
		observe(t, other, device.Call, protocol.Status, runningReport)
		device.set(timedOutReport)
	})
	calls := 0
	observe(t, held, func(ctx context.Context, request protocol.Request) (protocol.Response, error) {
		calls++
		if calls > 1 {
			return protocol.Response{}, errors.New("destination refused the connection")
		}
		return poll(ctx, request)
	}, protocol.Collect, timedOutReport, "observation_cache_write_failed")
	requireNewest(t, root, intent, runningReport)
}

// firstLockFault fails one lock acquisition of the task's records.
type firstLockFault struct {
	faultfixture.BaseFaultInjector
	lock    string
	refused bool
}

func (*firstLockFault) OnLockFileBarrier(string) error      { return nil }
func (*firstLockFault) OnLockParentDirBarrier(string) error { return nil }
func (f *firstLockFault) OnFlock(path string, operation int) error {
	if path != f.lock || operation&unix.LOCK_EX == 0 || f.refused {
		return nil
	}
	f.refused = true
	return errors.New("injected order read failure")
}

// An answer whose place among the kept ones could not be read follows none of
// them. The final result is kept all the same, and another state is asked for.
func TestAnswerWithoutItsOrderStillRecordsTheState(t *testing.T) {
	for _, test := range []struct {
		name, state string
		requests    int
	}{{"result", committedReport, 2}, {"time out", timedOutReport, 3}} {
		t.Run(test.name, func(t *testing.T) {
			root, intent := referenceRoot(t)
			reference, store := openObserver(t, root)
			device := &destination{state: runningReport}
			observe(t, reference, device.Call, protocol.Status, runningReport)
			fault := &firstLockFault{lock: filepath.Join(root, "remote-refs", intent.TaskID, ".operation.lock")}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			device.set(test.state)
			observe(t, reference, device.Call, protocol.Collect, test.state)
			requireNewest(t, root, intent, test.state)
			if requests := len(device.requests()); !fault.refused || requests != test.requests {
				t.Fatalf("destination was asked %d times after refusal=%t, want %d", requests, fault.refused, test.requests)
			}
		})
	}
}

// A save can wait long after its answer arrived; the record keeps the arrival.
func TestKeptObservationIsDatedWhenItsAnswerArrived(t *testing.T) {
	root, intent := referenceRoot(t)
	arrived := time.Date(2026, 12, 1, 10, 0, 0, 5, time.UTC)
	if _, err := observer(t, root).Observe(t.Context(), obscache.Answer{Response: report(runningReport), ReceivedAt: arrived}); err != nil {
		t.Fatal(err)
	}
	latest := requireNewest(t, root, intent, runningReport)
	if at, err := time.Parse(time.RFC3339Nano, latest.ObservedAt); err != nil || !at.Equal(arrived) {
		t.Fatalf("observed at %s, %v; want %s", latest.ObservedAt, err, arrived)
	}
}

// Answers asked one after another follow each other, except that one which
// does not name the result never hides it: an ended task has one final result.
func TestLaterAnswerKeepsTheFinalResult(t *testing.T) {
	for _, test := range []struct{ name, first, second, want string }{
		{"progress", queuedReport, runningReport, runningReport},
		{"question after work", runningReport, waitingReport, waitingReport},
		{"message to a committed task", committedReport, steerReport, committedReport},
		{"message to a rejected task", rejectedReport, steerReport, rejectedReport},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, intent := referenceRoot(t)
			reference := observer(t, root)
			device := &destination{state: test.first}
			observe(t, reference, device.Call, protocol.Status, test.first)
			device.set(test.second)
			observe(t, reference, device.Call, protocol.Status, test.second)
			requireNewest(t, root, intent, test.want)
			if requests := len(device.requests()); requests != 2 {
				t.Fatalf("destination was asked %d times, want 2", requests)
			}
		})
	}
}

// requireNewest reads the kept observation as a later process does.
func requireNewest(t *testing.T, root string, intent protocol.Intent, want string) obscache.Record {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	latest, err := obscache.ReadLast(t.Context(), reader, intent.TaskID, intent)
	if err != nil || string(latest.Response.Envelope) != want {
		t.Fatalf("newest kept observation = %s (sequence %d), %v; want %s", latest.Response.Envelope, latest.Sequence, err, want)
	}
	return latest
}
