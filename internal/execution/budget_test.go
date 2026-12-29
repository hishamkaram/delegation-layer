package execution

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestBudgetExpiryPersistsBeforeCompletionCancelsObservation(t *testing.T) {
	clock := clockfixture.NewManual()
	events := &tracefixture.Log{}
	preparing := make(chan struct{})
	persist := make(chan struct{})
	completionAttempt := make(chan struct{})
	completed := make(chan struct{})
	opts := Options{Hooks: Hooks{Event: events.Add}, Stopper: stopfixture.Prepare(func(deadline time.Time) (expiry.BudgetRequest, error) {
		if !deadline.Equal(clock.Now().Add(time.Second)) {
			return nil, errors.New("wrong deadline")
		}
		close(preparing)
		<-persist
		events.Add("intent-persisted")
		return func(ctx context.Context) error {
			<-ctx.Done()
			events.Add("observation-released")
			return nil
		}, nil
	})}
	owner, _ := armBudget(clock, time.Second, opts)
	var persistOnce sync.Once
	release := func() { persistOnce.Do(func() { close(persist) }) }
	t.Cleanup(func() {
		release()
		owner.complete(opts)
		select {
		case <-owner.done:
		case <-time.After(hanglimit.Duration):
			t.Error("budget observer did not join")
		}
	})
	clock.Tick(time.Second)
	select {
	case <-preparing:
	case <-owner.done:
		t.Fatalf("budget observer returned before preparation: %v", owner.await())
	case <-time.After(hanglimit.Duration):
		t.Fatal("budget observer did not reach preparation")
	}
	t.Cleanup(func() {
		release()
		select {
		case <-completed:
		case <-time.After(hanglimit.Duration):
			t.Error("budget completion did not join")
		}
	})
	go func() {
		close(completionAttempt)
		owner.complete(opts)
		close(completed)
	}()
	<-completionAttempt
	release()
	<-completed
	runfixture.Require(t, owner.await())
	tracefixture.Order(t, events.Snapshot(), "deadline-observed", "intent-persisted")
	tracefixture.Order(t, events.Snapshot(), "intent-persisted", "completion-observed")
	tracefixture.Order(t, events.Snapshot(), "completion-observed", "observation-released")
}

func TestBudgetPreparationFailurePreventsSupervisorOperation(t *testing.T) {
	clock := clockfixture.NewManual()
	failed := errors.New("durable stop intent failed")
	prepared := make(chan struct{})
	operated := make(chan struct{}, 1)
	opts := Options{Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
		close(prepared)
		return func(context.Context) error { operated <- struct{}{}; return nil }, failed
	})}
	owner, _ := armBudget(clock, time.Second, opts)
	t.Cleanup(func() { owner.complete(opts); <-owner.done })
	clock.Tick(time.Second)
	// A failed preparation can finish the observer before the test resumes.
	// Join first, then check both facts instead of racing their ready channels.
	select {
	case <-owner.done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("budget observer did not finish failed preparation")
	}
	select {
	case <-prepared:
	default:
		t.Fatal("budget observer returned without preparation")
	}
	owner.complete(opts)
	if !errors.Is(owner.await(), failed) {
		t.Fatal("lost durable preparation failure")
	}
	select {
	case <-operated:
		t.Fatal("failed preparation granted a supervisor operation")
	default:
	}
}

func TestBudgetCompletionPreventsEvenPreparation(t *testing.T) {
	clock := clockfixture.NewManual()
	called := make(chan struct{}, 1)
	opts := Options{Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
		called <- struct{}{}
		return nil, errors.New("unexpected preparation")
	})}
	owner, _ := armBudget(clock, time.Second, opts)
	owner.complete(opts)
	clock.Tick(time.Second)
	runfixture.Require(t, owner.await())
	select {
	case <-called:
		t.Fatal("completion-first created budget intent")
	default:
	}
}

func TestClockExpiryAtCompletionCannotCancelUndeliveredTimer(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	events := &tracefixture.Log{}
	preparations, requests := 0, 0
	opts := Options{Hooks: Hooks{Event: events.Add}, Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
		preparations++
		events.Add("intent-persisted")
		return func(context.Context) error { requests++; return nil }, nil
	})}
	owner, _ := armBudget(clock, time.Second, opts)
	runfixture.Require(t, owner.authorizeStart(opts))
	clock.Advance(time.Second)
	owner.complete(opts)
	runfixture.Require(t, owner.await())
	if preparations != 1 || requests != 1 {
		t.Fatalf("late completion lost expiry: preparations=%d requests=%d", preparations, requests)
	}
	tracefixture.Order(t, events.Snapshot(), "intent-persisted", "completion-observed")
}

func TestBudgetPreparationErrorCannotGrantReturnedRequest(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	failure := errors.New("stop intent barrier failed")
	requests := 0
	opts := Options{Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
		return func(context.Context) error { requests++; return nil }, failure
	})}
	owner, _ := armBudget(clock, time.Second, opts)
	clock.Advance(time.Second)
	owner.complete(opts)
	if !errors.Is(owner.await(), failure) {
		t.Fatal("lost failed preparation")
	}
	if requests != 0 {
		t.Fatal("failed preparation granted a supervisor operation")
	}
}

func TestDetachBudgetRequestContextOnlyDetachesOwnerContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if got := DetachBudgetRequestContext(ctx); got != ctx {
		t.Fatal("ordinary caller context was detached")
	}

	ownerContext := context.WithValue(ctx, budgetRequestContextMarker, true)
	detached := DetachBudgetRequestContext(ownerContext)
	cancel()
	if detached.Err() != nil || detached.Done() != nil {
		t.Fatalf("owner context remained cancelable: err=%v done=%v", detached.Err(), detached.Done())
	}
}
