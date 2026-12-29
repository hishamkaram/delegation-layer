package execution

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestUnlimitedBudgetDoesNotArmExpiryOrExpireAfterFormerDefault(t *testing.T) {
	clock := &clockfixture.Counted{Advancing: clockfixture.NewAdvancing()}
	opts := Options{Clock: clock}
	budget := armBudgetUntil(clock, time.Time{}, opts)
	t.Cleanup(func() { budget.complete(opts); runfixture.Require(t, budget.await()) })
	clock.Advance(24 * time.Hour)
	if clock.Timers() != 0 {
		t.Fatal("unlimited execution armed an expiry timer")
	}
	if _, bounded := budget.workContext.Deadline(); bounded {
		t.Fatal("unlimited work advertises a deadline")
	}
	runfixture.Require(t, budget.authorize(opts, "after-former-default"))
}

func TestUnlimitedBudgetRetainsExplicitOutputSilenceStop(t *testing.T) {
	clock := newSilenceTestClock()
	stopped := make(chan string, 1)
	opts := Options{Clock: clock, Stopper: silenceTestStopper{prepare: func(_ time.Time, cause string) (expiry.BudgetRequest, error) {
		return func(context.Context) error { stopped <- cause; return nil }, nil
	}}}
	budget := armBudgetUntil(clock, time.Time{}, opts)
	t.Cleanup(func() { budget.complete(opts); runfixture.Require(t, budget.await()) })
	budget.configureOutputSilence(time.Minute)
	budget.providerStarted()
	awaitSilenceTimer(t, clock)
	clock.advance(time.Minute)
	select {
	case cause := <-stopped:
		if cause != silencepolicy.StopCauseOutputSilence {
			t.Fatalf("unlimited execution selected %q instead of output silence", cause)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("explicit output silence did not stop unlimited work")
	}
}

func TestUnlimitedBudgetPreservesEarlierParentDeadline(t *testing.T) {
	clock := &clockfixture.Counted{Advancing: clockfixture.NewAdvancing()}
	deadline := clock.Now().Add(time.Hour)
	parent, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	opts := Options{Clock: clock}
	budget := armBudgetUntilContext(parent, clock, time.Time{}, opts)
	t.Cleanup(func() { budget.complete(opts); runfixture.Require(t, budget.await()) })
	actual, bounded := budget.workContext.Deadline()
	if !bounded || !actual.Equal(deadline) || clock.Timers() != 1 {
		t.Fatal("unlimited child discarded its parent's finite bound")
	}
}
