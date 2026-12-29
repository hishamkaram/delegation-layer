package supervision_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
)

type supervisedContextKey struct{}

func TestRunSupervisedContextRejectsInvalidWorkContexts(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "missing context"},
		{name: "already canceled", ctx: canceled, want: context.Canceled},
	}
	for _, input := range cases {
		t.Run(input.name, func(t *testing.T) {
			workErr, stopErr := execution.RunSupervisedContext(input.ctx, time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: stopfixture.NoExpiry(t)}, func(execution.PreflightScope) error {
				t.Error("invalid caller context entered work")
				return nil
			})
			if workErr == nil || stopErr != nil {
				t.Fatalf("invalid context result: work=%v stop=%v", workErr, stopErr)
			}
			if input.want != nil && !errors.Is(workErr, input.want) {
				t.Fatalf("invalid context lost its error: got %v, want %v", workErr, input.want)
			}
		})
	}
}

func TestRunSupervisedContextInheritsValuesAndRevokesStart(t *testing.T) {
	parent := context.WithValue(t.Context(), supervisedContextKey{}, "caller-value")
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	clock := &clockfixture.Counted{Advancing: clockfixture.NewAdvancing()}
	closed, starts := 0, 0
	lifetime := lifetimefixture.Cleanup{Close: func(cleanup context.Context) error {
		closed++
		if cleanup.Err() != nil || cleanup.Done() != nil || cleanup.Value(supervisedContextKey{}) != "caller-value" {
			t.Errorf("cleanup lost its detached owner scope: %v", cleanup.Err())
		}
		return nil
	}}
	workErr, stopErr := execution.RunSupervisedContext(ctx, clock.Now().Add(time.Minute), execution.SupervisedOptions{
		Clock: clock, Stopper: stopfixture.NoExpiry(t), Lifetime: lifetime,
	}, func(scope execution.PreflightScope) error {
		if scope.Context().Value(supervisedContextKey{}) != "caller-value" {
			t.Error("work context lost caller values")
		}
		cancel()
		if !errors.Is(scope.Context().Err(), context.Canceled) {
			t.Error("work context did not inherit cancellation")
		}
		return scope.Start(func() error { starts++; return nil })
	})
	if !errors.Is(workErr, context.Canceled) || stopErr != nil || starts != 0 || closed != 1 || clock.Timers() != 1 {
		t.Fatalf("cancellation failed to revoke start and join cleanup: work=%v stop=%v starts=%d closes=%d timers=%d", workErr, stopErr, starts, closed, clock.Timers())
	}
}

func requireDeadline(t *testing.T, ctx context.Context, want time.Time, message string) {
	t.Helper()
	if actual, present := ctx.Deadline(); !present || !actual.Equal(want) {
		t.Error(message)
	}
}

func TestRunSupervisedContextEarlierParentDeadlineReachesStopOwnerDuringWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		defer cancel()
		deadline, ok := parent.Deadline()
		if !ok {
			t.Fatal("parent deadline is missing")
		}
		stopped := make(chan time.Time, 1)
		watchdog := time.NewTimer(3 * time.Second)
		defer watchdog.Stop()
		stopper := stopfixture.Prepare(func(observed time.Time) (expiry.BudgetRequest, error) {
			stopped <- observed
			return func(ctx context.Context) error {
				requireDeadline(t, ctx, deadline, "normal stop observation lost inherited deadline")
				return nil
			}, nil
		})
		workErr, stopErr := execution.RunSupervisedContext(parent, deadline.Add(time.Hour), execution.SupervisedOptions{Stopper: stopper}, func(scope execution.PreflightScope) error {
			requireDeadline(t, scope.Context(), deadline, "work advertised the later deadline")
			// Work remains blocked until the deadline timer invokes the stop owner. Its
			// own context cancellation cannot make this test accidentally pass.
			select {
			case observed := <-stopped:
				if !observed.Equal(deadline) {
					t.Errorf("stop prepared for %s, want parent deadline %s", observed, deadline)
				}
				return nil
			case <-watchdog.C:
				return errors.New("inherited deadline did not reach the stop owner during work")
			}
		})
		if !errors.Is(workErr, budgetctx.ErrExpiredBeforeStart) || stopErr != nil {
			t.Fatalf("earlier parent deadline did not own actual expiry: work=%v stop=%v", workErr, stopErr)
		}
	})
}

func TestRunSupervisedContextJoinsCanceledWorkAndCleanupFault(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cleanupFault := errors.New("owned cleanup failure")
	lifetime := lifetimefixture.Cleanup{Close: func(cleanup context.Context) error {
		if cleanup.Err() != nil {
			t.Error("caller cancellation revoked owned cleanup")
		}
		return cleanupFault
	}}
	workErr, stopErr := execution.RunSupervisedContext(ctx, time.Now().Add(time.Minute), execution.SupervisedOptions{
		Stopper: stopfixture.NoExpiry(t), Lifetime: lifetime,
	}, func(execution.PreflightScope) error { cancel(); return nil })
	if !errors.Is(workErr, context.Canceled) || !errors.Is(workErr, cleanupFault) || stopErr != nil {
		t.Fatalf("lost cancellation/cleanup cause: work=%v stop=%v", workErr, stopErr)
	}
}
