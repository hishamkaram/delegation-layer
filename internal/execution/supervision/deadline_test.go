package supervision_test

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
)

func TestSupervisedScopeBorrowsOneDeadlineAndExpiresOnReturn(t *testing.T) {
	clock := &clockfixture.Counted{Advancing: clockfixture.NewAdvancing()}
	deadline := clock.Now().Add(time.Minute)
	var saved execution.PreflightScope
	workErr, stopErr := execution.RunSupervised(deadline, execution.SupervisedOptions{
		Clock: clock,
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			t.Error("completed inspection requested a stop")
			return nil, errors.New("unexpected stop")
		}),
	}, func(scope execution.PreflightScope) error {
		saved = scope
		if actual, ok := scope.Context().Deadline(); !ok || !actual.Equal(deadline) {
			t.Error("scope lost the persisted absolute deadline")
		}
		return scope.Authorize()
	})
	if workErr != nil || stopErr != nil || clock.Timers() != 1 {
		t.Fatalf("work=%v stop=%v timers=%d", workErr, stopErr, clock.Timers())
	}
	if saved.Context().Err() == nil || saved.Authorize() == nil {
		t.Fatal("retained callback scope still authorizes work")
	}
}

func TestSupervisedCompletionClosesLifetimeBeforeReturning(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	events := &tracefixture.Log{}
	workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{
		Clock:    clock,
		Lifetime: lifetimefixture.Recording{Events: events},
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			t.Error("completed inspection requested a stop")
			return nil, errors.New("unexpected stop")
		}),
	}, func(execution.PreflightScope) error {
		events.Add("inspection-work")
		return nil
	})
	if workErr != nil || stopErr != nil {
		t.Fatalf("work=%v stop=%v", workErr, stopErr)
	}
	tracefixture.Order(t, events.Snapshot(), "inspection-work", "lifetime-close")
}

func TestSupervisedQueuedExpiryDoesNotEnterWork(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	preparations := 0
	workErr, stopErr := execution.RunSupervised(clock.Now(), execution.SupervisedOptions{
		Clock: clock,
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			preparations++
			return func(context.Context) error { return nil }, nil
		}),
	}, func(execution.PreflightScope) error {
		t.Error("expired queued worker entered native work")
		return nil
	})
	if !errors.Is(workErr, budgetctx.ErrExpiredBeforeStart) || stopErr != nil || preparations != 1 {
		t.Fatalf("work=%v stop=%v preparations=%d", workErr, stopErr, preparations)
	}
}

func TestSupervisedStartGateRefusesClockExpiredStart(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	starts := 0
	workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{
		Clock: clock,
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			return func(context.Context) error { return nil }, nil
		}),
	}, func(scope execution.PreflightScope) error {
		clock.Advance(time.Minute)
		return scope.Start(func() error {
			starts++
			return nil
		})
	})
	if !errors.Is(workErr, budgetctx.ErrExpiredBeforeStart) || stopErr != nil || starts != 0 {
		t.Fatalf("expired start gate launched native work: work=%v stop=%v starts=%d", workErr, stopErr, starts)
	}
}

func TestSupervisedLateSuccessCannotBecomeEligible(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	preparations := 0
	workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{
		Clock: clock,
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			preparations++
			return func(context.Context) error { return nil }, nil
		}),
	}, func(execution.PreflightScope) error {
		clock.Advance(time.Minute)
		return nil
	})
	if !errors.Is(workErr, budgetctx.ErrExpiredBeforeStart) || stopErr != nil || preparations != 1 {
		t.Fatalf("late success accepted: work=%v stop=%v preparations=%d", workErr, stopErr, preparations)
	}
}

func TestSupervisedExpiryBetweenFinalGateAndCompletionIsRejected(t *testing.T) {
	clock := &clockfixture.Stepping{Advancing: clockfixture.NewAdvancing()}
	workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{
		Clock: clock,
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			return func(context.Context) error { return nil }, nil
		}),
	}, func(execution.PreflightScope) error {
		clock.StepAfterRead()
		return nil
	})
	if !errors.Is(workErr, budgetctx.ErrExpiredBeforeStart) || stopErr != nil {
		t.Fatalf("completion lost expiry: work=%v stop=%v", workErr, stopErr)
	}
}

func TestSupervisedExpiryCancelsObservationButWaitsForOwnedWork(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{
			Clock: clock,
			Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
				return func(context.Context) error { return nil }, nil
			}),
		}, func(scope execution.PreflightScope) error {
			close(entered)
			<-scope.Context().Done()
			close(canceled)
			<-release
			return nil
		})
		finished <- errors.Join(workErr, stopErr)
	}()
	<-entered
	clock.Advance(time.Minute)
	clock.Tick()
	<-canceled
	select {
	case err := <-finished:
		t.Fatalf("expiry abandoned owned inspection work: %v", err)
	default:
	}
	close(release)
	if err := <-finished; !errors.Is(err, budgetctx.ErrExpiredBeforeStart) {
		t.Fatalf("expired work became eligible: %v", err)
	}
}

type supervisedCloseLifetime struct {
	events *tracefixture.Log
	closed chan struct{}
}

func (*supervisedCloseLifetime) StartCommand(_ *exec.Cmd, start func() error) error { return start() }
func (*supervisedCloseLifetime) FinishCommand(context.Context, *exec.Cmd) error     { return nil }
func (*supervisedCloseLifetime) Terminate(context.Context) error                    { return nil }
func (l *supervisedCloseLifetime) CloseTask(context.Context) error {
	l.events.Add("lifetime-close")
	close(l.closed)
	return nil
}

func TestSupervisedExpiryAwaitsStopBeforeClosingLifetime(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	events := &tracefixture.Log{}
	workEntered := make(chan struct{})
	stopEntered := make(chan struct{})
	stopRelease := make(chan struct{})
	lifetime := &supervisedCloseLifetime{events: events, closed: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{
			Clock:    clock,
			Lifetime: lifetime,
			Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
				return func(context.Context) error {
					events.Add("stop-start")
					close(stopEntered)
					<-stopRelease
					events.Add("stop-finished")
					return nil
				}, nil
			}),
		}, func(scope execution.PreflightScope) error {
			close(workEntered)
			<-scope.Context().Done()
			return nil
		})
		done <- errors.Join(workErr, stopErr)
	}()
	<-workEntered
	clock.Advance(time.Minute)
	clock.Tick()
	<-stopEntered
	select {
	case <-lifetime.closed:
		t.Fatal("lifetime closed before the prepared stop request completed")
	default:
	}
	close(stopRelease)
	if err := <-done; !errors.Is(err, budgetctx.ErrExpiredBeforeStart) {
		t.Fatalf("expiry result = %v, want budget expiry", err)
	}
	tracefixture.Order(t, events.Snapshot(), "stop-finished", "lifetime-close")
}
