package runtime

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/joinfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/wakefixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/descriptorfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestSchedulerWaitJoinsProductionWakerOnResultAndCancellation(t *testing.T) {
	for _, mode := range []string{"result", "cancellation", "cancellation_with_fault"} {
		t.Run(mode, func(t *testing.T) { testWaitJoin(t, mode) })
	}
}

func testWaitJoin(t *testing.T, mode string) {
	t.Helper()
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	waker, release := joinfixture.New(t)
	if mode == "cancellation_with_fault" {
		waker.Fault = errors.New("wake source fault during cancellation")
	}
	l, parent := testLoop(t, Config{Store: store, Clock: clock, Waker: waker})
	ctx, cancel := context.WithCancel(parent)
	done := make(chan error, 1)
	joined := make(chan struct{})
	go func() { defer close(joined); done <- l.wait(ctx) }()
	t.Cleanup(func() { cancel(); release(); testgate.Receive(t, joined) })
	waitCtx := waker.AwaitEntry(t)
	if mode == "result" {
		l.results <- taskResult{occurrence: prior, state: absent(clock.Now())}
	} else {
		cancel()
	}
	waker.AwaitReturn(t)
	if !errors.Is(waitCtx.Err(), context.Canceled) {
		t.Fatalf("loop did not cancel the production wait: %v", waitCtx.Err())
	}
	select {
	case err := <-done:
		t.Fatalf("loop returned without joining its wait: %v", err)
	default:
	}
	assertWakeResultRelease(t, parent, store, prior.TaskID, false)
	release()
	waitErr := testgate.Receive(t, done)
	if mode == "result" {
		if waitErr != nil {
			t.Fatal(waitErr)
		}
		assertWakeResultRelease(t, parent, store, prior.TaskID, true)
	} else if !errors.Is(waitErr, context.Canceled) || (waker.Fault != nil && !errors.Is(waitErr, waker.Fault)) {
		t.Fatalf("joined cancellation lost a cause: %v", waitErr)
	}
}

func assertWakeResultRelease(t *testing.T, ctx context.Context, store contract.Store, taskID string, released bool) {
	t.Helper()
	stored, err := store.GetOccurrence(ctx, taskID)
	if err != nil || (stored.Release != nil) != released {
		t.Fatalf("worker result release=%v, want %t: %v", stored.Release, released, err)
	}
}

func TestSchedulerRunRetainsWakeSourceFault(t *testing.T) {
	fault := errors.New("wake source unavailable")
	clock := testclock.New(testclock.Instant("2026-01-01T00:00:00Z"))
	waker := wakefixture.Func(func(context.Context) error { return fault })
	err := Run(t.Context(), Config{
		Store: storefixture.Database(t), Tasks: blockedTasks(t.Context(), make(chan DispatchRequest, 1)), Clock: clock, Waker: waker,
	})
	if !errors.Is(err, fault) {
		t.Fatalf("Run hid wake source fault: %v", err)
	}
}

// The standalone path accepts a clock that cannot wait. A second scan must come
// from the default Waker rather than from business wall time or task results.
type scanCountingStore struct {
	contract.Store
	scans  int
	cancel context.CancelFunc
}

func (s *scanCountingStore) ActiveOccurrences(ctx context.Context, page contract.ActivePage) (contract.ActivePageResult, error) {
	s.scans++
	if s.scans == 2 {
		s.cancel()
	}
	return s.Store.ActiveOccurrences(ctx, page)
}

func TestSchedulerStandaloneRunDefaultsWaker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	store := &scanCountingStore{Store: storefixture.Database(t), cancel: cancel}
	clock := testclock.New(testclock.Instant("2026-01-01T00:00:00Z"))
	started := time.Now()
	err := Run(ctx, Config{
		Store: store, Tasks: blockedTasks(t.Context(), make(chan DispatchRequest, 1)), Clock: clock,
	})
	if err != nil || store.scans != 2 || time.Since(started) < IdleInterval {
		t.Fatalf("standalone timer wake: scans=%d elapsed=%s err=%v", store.scans, time.Since(started), err)
	}
}

func TestSchedulerSelectedResultRetainsCleanupGraphWhenJoiningWakerFails(t *testing.T) {
	for _, marked := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary task fault", true: "marked cleanup fault"}[marked], func(t *testing.T) {
			store := storefixture.Database(t)
			created := testclock.Instant("2026-01-01T00:00:00Z")
			storefixture.Create(t, store, 1, created)
			prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
			clock := testclock.New(created.Add(90 * time.Second))
			waker, release := joinfixture.Fault(t)
			retained := descriptorfixture.New(t)
			resultErr := error(retained)
			if marked {
				resultErr = fmt.Errorf("selected task: %w", errors.Join(runfailure.ErrTaskCleanupUnresolved, retained))
			}
			l, parent := testLoop(t, Config{Store: store, Clock: clock, Waker: waker})
			ctx, cancel := context.WithCancel(parent)
			done, joined := make(chan error, 1), make(chan struct{})
			t.Cleanup(func() { cancel(); release(); testgate.Receive(t, joined) })
			go func() { defer close(joined); done <- l.wait(ctx) }()
			waker.AwaitEntry(t)
			l.results <- taskResult{occurrence: prior, state: absent(clock.Now()), err: resultErr}
			waker.AwaitReturn(t)
			release()
			err := testgate.Receive(t, done)
			if !errors.Is(err, waker.Fault) {
				t.Fatalf("joining fault lost: %v", err)
			}
			if marked {
				descriptorfixture.AssertGraph(t, err, retained)
			} else if errors.Is(err, retained) {
				t.Fatalf("ordinary task fault became fatal: %v", err)
			}
			assertWakeOccurrenceUnchanged(t, parent, store, prior)
		})
	}
}

func TestSchedulerRunJoinsRemainingWorkerAfterSelectedResultAndWakerFault(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	storefixture.Create(t, store, 2, created)
	clock := testclock.New(created.Add(30 * time.Second))
	initial := wakefixture.New()
	waker, releaseWake := joinfixture.Fault(t)
	retained := descriptorfixture.New(t)
	firstGate, secondGate := make(chan struct{}), make(chan struct{})
	var firstOnce, secondOnce sync.Once
	releaseFirst := func() { firstOnce.Do(func() { close(firstGate) }) }
	releaseSecond := func() { secondOnce.Do(func() { close(secondGate) }) }
	started := make(chan DispatchRequest, 2)
	secondFault := errors.New("remaining worker cleanup fault")
	tasks := taskFuncs{dispatch: func(request DispatchRequest) (TaskState, error) {
		started <- request
		if request.Definition.ScheduleID == storefixture.ID(1) {
			<-firstGate
			return absent(clock.Now()), errors.Join(runfailure.ErrTaskCleanupUnresolved, retained)
		}
		<-secondGate
		return absent(clock.Now()), errors.Join(runfailure.ErrTaskCleanupUnresolved, secondFault)
	}}
	firstWait := true
	wake := wakefixture.Func(func(ctx context.Context) error {
		if firstWait {
			firstWait = false
			return initial.Wait(ctx)
		}
		return waker.Wait(ctx)
	})
	ctx, cancel := context.WithCancel(t.Context())
	done, joined := make(chan error, 1), make(chan struct{})
	t.Cleanup(func() { cancel(); releaseFirst(); releaseSecond(); releaseWake(); testgate.Receive(t, joined) })
	go func() {
		defer close(joined)
		done <- Run(ctx, Config{Store: store, Tasks: tasks, Clock: clock, Waker: wake})
	}()
	wait := wakefixture.Next(t, initial)
	clock.Set(created.Add(time.Minute))
	close(wait.Wake)
	requests := []DispatchRequest{testgate.Receive(t, started), testgate.Receive(t, started)}
	before := make([]scheduleoccurrence.Occurrence, 0, len(requests))
	for _, request := range requests {
		occurrence, err := store.GetOccurrence(t.Context(), request.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		before = append(before, occurrence)
	}
	waker.AwaitEntry(t)
	releaseFirst()
	waker.AwaitReturn(t)
	releaseWake()
	select {
	case err := <-done:
		t.Fatalf("Run returned before remaining worker settled: %v", err)
	default:
	}
	releaseSecond()
	err := testgate.Receive(t, done)
	descriptorfixture.AssertGraph(t, err, retained)
	if !errors.Is(err, waker.Fault) || !errors.Is(err, secondFault) {
		t.Fatalf("Run lost joined waker/remaining-worker causes: %v", err)
	}
	for _, occurrence := range before {
		assertWakeOccurrenceUnchanged(t, t.Context(), store, occurrence)
	}
}

func assertWakeOccurrenceUnchanged(t *testing.T, ctx context.Context, store contract.Store, before scheduleoccurrence.Occurrence) {
	t.Helper()
	after, err := store.GetOccurrence(ctx, before.TaskID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("joining waker fault changed occurrence: before=%+v after=%+v err=%v", before, after, err)
	}
}
