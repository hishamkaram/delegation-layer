package guardian

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func TestUnlimitedGuardianSeparatesExecutionFromControlBounds(t *testing.T) {
	g := &Guardian{options: guardiansetup.Options{Unlimited: true, Now: time.Now}}
	if g.deadlineReached() {
		t.Fatal("unlimited guardian considers execution expired")
	}
	timer, events := lifetimeGuardianDeadlineTimer(time.Time{})
	if timer != nil || events != nil {
		t.Fatal("unlimited guardian armed an execution expiry timer")
	}
	idle, cancelIdle := g.receiveContext(context.Background())
	defer cancelIdle()
	if _, bounded := idle.Deadline(); bounded {
		t.Fatal("idle unlimited guardian inherited a finite execution bound")
	}
	for _, check := range []struct {
		name    string
		bound   time.Duration
		context func(context.Context) (context.Context, context.CancelFunc)
	}{
		{"control", 10 * time.Second, g.workContext},
		{"startup", 30 * time.Second, g.startupContext},
	} {
		t.Run(check.name, func(t *testing.T) {
			before := time.Now()
			ctx, cancel := check.context(context.Background())
			defer cancel()
			deadline, bounded := ctx.Deadline()
			if !bounded || deadline.Before(before.Add(check.bound)) || deadline.After(time.Now().Add(check.bound)) {
				t.Fatal("unlimited execution lost its independent operation bound")
			}
			parent, end := context.WithDeadline(context.Background(), before.Add(time.Second))
			defer end()
			child, endChild := check.context(parent)
			defer endChild()
			actual, bounded := child.Deadline()
			if !bounded || !actual.Equal(before.Add(time.Second)) {
				t.Fatal("operation extended its caller's earlier deadline")
			}
		})
	}
}

func unlimitedGuardianFixture(t *testing.T, stop func() (bool, error)) *lifetimeGuardianTestFixture {
	t.Helper()
	return newLifetimeGuardianTestFixtureWithOptionsAndContext(t, t.Context(), time.Now().Add(48*time.Hour), nil,
		lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil,
		func(scope *scopefixture.Scope) { scope.SetEmptyResults([]bool{false, true}) },
		func(options *guardiansetup.Options) {
			options.Deadline, options.Unlimited = time.Time{}, true
			options.StartupDeadline = time.Now().Add(guardiansetup.UnlimitedStartupTimeout)
			options.Now, options.UserStop = time.Now, stop
			if stop != nil {
				options.StopPoll = time.Minute
			}
		})
}

func TestUnlimitedGuardianBoundsMissingWorkerHello(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := unlimitedGuardianFixture(t, nil)
		synctest.Wait()
		time.Sleep(guardiansetup.UnlimitedStartupTimeout + time.Second)
		synctest.Wait()
		// The worker never exits on its own: only the guardian's abort of the
		// unacknowledged worker can end its Wait (#252).
		if err := fixture.waitRun(t); !errors.Is(err, errLifetimeGuardianStartupDeadline) {
			t.Fatalf("missing hello: %v", err)
		}
		_, terminated, _ := fixture.scope.Counts()
		if terminated != 1 {
			t.Fatalf("missing hello termination=%d", terminated)
		}
		assertUnacknowledgedWorkerAborted(t, fixture)
	})
}

func TestUnlimitedGuardianWaitsPastFormerDefaultsAndStillCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requested atomic.Bool
		fixture := unlimitedGuardianFixture(t, func() (bool, error) { return requested.Load(), nil })
		fixture.callMust(t, "hello", fixture.message(guardianwire.Hello, 0, 0))
		fixture.callMust(t, "begin", fixture.message(guardianwire.Begin, 1, 0))
		fixture.callMust(t, "started", fixture.message(guardianwire.Started, 1, 101))
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		_, terminated, _ := fixture.scope.Counts()
		if terminated != 0 {
			t.Fatal("unlimited execution expired while idle")
		}
		select {
		case <-fixture.runExited:
			t.Fatal("unlimited guardian exited while idle")
		default:
		}
		requested.Store(true)
		time.Sleep(time.Minute)
		synctest.Wait()
		fixture.worker.Release()
		if err := fixture.waitRun(t); !errors.Is(err, errLifetimeGuardianStopRequested) {
			t.Fatalf("user stop: %v", err)
		}
		causes := fixture.records.TerminationCauses()
		if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRequested {
			t.Fatalf("stop causes=%v", causes)
		}
		_, terminated, _ = fixture.scope.Counts()
		if terminated != 1 {
			t.Fatalf("native termination=%d", terminated)
		}
	})
}
