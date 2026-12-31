package execution

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// startupLimit is the documented wait. A test must not follow a changed value.
const startupLimit = 2 * time.Minute

type startupFixture struct {
	t       *testing.T
	clock   *silenceTestClock
	budget  *budgetOwner
	stopped chan silenceRunStop
}

// newStartupFixture arms a budget, or none when it is zero.
func newStartupFixture(t *testing.T, budget time.Duration) *startupFixture {
	t.Helper()
	f := &startupFixture{t: t, clock: newSilenceTestClock(), stopped: make(chan silenceRunStop, 1)}
	opts := Options{Stopper: silenceTestStopper{prepare: func(deadline time.Time, cause string) (expiry.BudgetRequest, error) {
		return func(context.Context) error { f.stopped <- silenceRunStop{deadline, cause}; return nil }, nil
	}}}
	var deadline time.Time
	if budget > 0 {
		deadline = f.clock.Now().Add(budget)
	}
	f.budget = armBudgetUntil(f.clock, deadline, opts)
	if budget > 0 {
		awaitSilenceTimer(t, f.clock)
	}
	t.Cleanup(func() { f.budget.complete(opts); runfixture.Require(t, f.budget.await()) })
	return f
}

func (f *startupFixture) requireStop(cause string, deadline time.Time) {
	f.t.Helper()
	select {
	case stop := <-f.stopped:
		if stop.cause != cause || !stop.deadline.Equal(deadline) {
			f.t.Fatalf("stop=%+v, want %s at %s", stop, cause, deadline)
		}
	case <-time.After(hanglimit.Duration):
		f.t.Fatalf("no %s stop", cause)
	}
}

// requireNoStop joins the timer owner first, so no stop can come later.
func (f *startupFixture) requireNoStop() {
	f.t.Helper()
	f.budget.complete(Options{})
	runfixture.Require(f.t, f.budget.await())
	select {
	case stop := <-f.stopped:
		f.t.Fatalf("stopped a provider that started: %+v", stop)
	default:
	}
}

func (f *startupFixture) awaitDropped() {
	f.t.Helper()
	select {
	case <-f.clock.stopped:
	case <-time.After(hanglimit.Duration):
		f.t.Fatal("the startup limit stayed armed")
	}
}

func TestBlockedStartupEndsAfterAFixedLimitWithoutABudget(t *testing.T) {
	f := newStartupFixture(t, 0)
	limit := f.clock.Now().Add(startupLimit)
	f.budget.startupBlocked()
	if armed := awaitSilenceTimer(t, f.clock); !armed.Equal(limit) {
		t.Fatalf("limit=%s, want %s", armed, limit)
	}
	f.clock.advance(startupLimit - time.Second)
	f.budget.startupBlocked()
	f.clock.advance(time.Second)
	f.requireStop("recovery", limit)
}

func TestFinishedStartupDropsTheLimitForGood(t *testing.T) {
	f := newStartupFixture(t, 0)
	f.budget.startupBlocked()
	awaitSilenceTimer(t, f.clock)
	f.budget.startupFinished()
	f.awaitDropped()
	f.budget.startupBlocked()
	f.clock.advance(2 * startupLimit)
	f.requireNoStop()
}

func TestAnExitedProviderIsNotStoppedForItsStartup(t *testing.T) {
	f := newStartupFixture(t, 0)
	f.budget.startupBlocked()
	awaitSilenceTimer(t, f.clock)
	f.budget.providerWaited()
	f.awaitDropped()
	f.clock.advance(2 * startupLimit)
	f.requireNoStop()
}

func TestALateStartCannotReviveABlockedStartup(t *testing.T) {
	f := newStartupFixture(t, 0)
	limit := f.clock.Now().Add(startupLimit)
	f.budget.startupBlocked()
	awaitSilenceTimer(t, f.clock)
	// Move the clock without delivering the timer.
	f.clock.mu.Lock()
	f.clock.now = limit
	f.clock.mu.Unlock()
	f.budget.startupFinished()
	f.requireStop("recovery", limit)
}

func TestLimitsOfTheUserWinOverTheStartupLimit(t *testing.T) {
	t.Run("budget", func(t *testing.T) {
		f := newStartupFixture(t, startupLimit)
		deadline := f.clock.Now().Add(startupLimit)
		f.budget.startupBlocked()
		awaitSilenceTimer(t, f.clock)
		f.clock.advance(startupLimit)
		f.requireStop("budget", deadline)
	})
	t.Run("output silence", func(t *testing.T) {
		f := newStartupFixture(t, time.Hour)
		deadline := f.clock.Now().Add(startupLimit)
		f.budget.configureOutputSilence(startupLimit)
		f.budget.providerStarted()
		awaitSilenceTimer(t, f.clock)
		f.budget.startupBlocked()
		awaitSilenceTimer(t, f.clock)
		f.clock.advance(startupLimit)
		f.requireStop(silencepolicy.StopCauseOutputSilence, deadline)
	})
}

func TestRunSealsWhyItEndedABlockedStartup(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, _ *Plan) {
		meta.RequestedConfig.Interactive = true
		meta.RequestedConfig.Budget = "1h0m0s"
	})
	clock := newSilenceTestClock()
	exited, stopped := make(chan struct{}), make(chan string, 1)
	opts := Options{Clock: clock, Interaction: &userfixture.Protocol{}, Hooks: Hooks{
		Wait: func(cmd *exec.Cmd) error {
			<-exited
			return cmd.Wait()
		},
		// The provider asks and then prints nothing more.
		Capture: func(name string, dst io.Writer, src io.Reader) error {
			if name == "stdout" {
				if _, err := io.WriteString(dst, "blocked\n"); err != nil {
					return err
				}
			}
			_, err := io.Copy(dst, src)
			return err
		},
	}, Stopper: silenceTestStopper{prepare: func(_ time.Time, cause string) (expiry.BudgetRequest, error) {
		return func(context.Context) error { stopped <- cause; close(exited); return nil }, nil
	}}}
	done := make(chan outcome.Result, 1)
	go func() { done <- Run(td, permit, plan, opts) }()
	advanceToStartupLimit(t, clock)
	select {
	case result := <-done:
		runfixture.Require(t, result.Error)
		runfixture.Require(t, result.StopError)
	case <-time.After(hanglimit.Duration):
		t.Fatal("a blocked startup did not end")
	}
	if cause := <-stopped; cause != "recovery" {
		t.Fatalf("cause=%q", cause)
	}
	data, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	var seal exitrecord.ProviderExitRecord
	runfixture.Require(t, json.Unmarshal(data, &seal))
	const want = "provider startup stayed blocked after a question that nobody could answer"
	if seal.Error != want {
		t.Fatalf("seal=%+v", seal)
	}
	if records, err := td.ReadStopRecords(); err != nil || len(records) != 0 {
		t.Fatalf("stop records=%+v %v", records, err)
	}
}

// advanceToStartupLimit skips the budget and inbox timers.
func advanceToStartupLimit(t *testing.T, clock *silenceTestClock) {
	t.Helper()
	limit := clock.Now().Add(startupLimit)
	for !awaitSilenceTimer(t, clock).Equal(limit) {
	}
	clock.advance(startupLimit)
}
