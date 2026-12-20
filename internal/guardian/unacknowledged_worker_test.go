package guardian

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

// assertUnacknowledgedWorkerAborted checks that the guardian ended a worker
// that never received its hello acknowledgement exactly once, by its observed
// identity, and only after termination evidence became durable (#252).
func assertUnacknowledgedWorkerAborted(t *testing.T, f *lifetimeGuardianTestFixture) {
	t.Helper()
	aborts, unwaited := f.worker.Aborts()
	want, err := processidentity.NewProcessRef(303, "worker-start-token")
	if err != nil {
		t.Fatal(err)
	}
	if len(aborts) != 1 || aborts[0] != want || len(unwaited) != 0 {
		t.Fatalf("worker aborts = %v unwaited kills = %v, want one exact abort of %v", aborts, unwaited, want)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "worker-abort", "worker-exited", "worker-wait-record", "release")
}

func TestLifetimeGuardianFiniteDeadlineAbortsWorkerWithoutHello(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
			t, t.Context(), start.Add(lifetimeGuardianScenarioBudget), nil,
			lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil,
			func(options *guardiansetup.Options) {
				options.Deadline = start.Add(time.Minute)
				options.Now = time.Now
			},
		)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if err := f.waitRun(t); !errors.Is(err, errLifetimeGuardianDeadline) {
			t.Fatalf("Run error = %v, want deadline", err)
		}
		assertUnacknowledgedWorkerAborted(t, f)
	})
}

// After the hello acknowledgement was attempted the worker may own launches,
// so the guardian never aborts it.
func TestLifetimeGuardianNeverAbortsAcknowledgedWorker(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	if aborts, unwaited := f.worker.Aborts(); len(aborts) != 0 || len(unwaited) != 0 {
		t.Fatalf("acknowledged worker aborts = %v unwaited kills = %v, want none", aborts, unwaited)
	}
}

// Without an observable identity the worker is killed before its single Wait
// begins, while its PID cannot be reused.
func TestLifetimeGuardianKillsUnobservedWorkerBeforeWait(t *testing.T) {
	observeErr := errors.New("worker identity unobservable")
	f := newLifetimeGuardianTestFixtureWithOptions(t, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil,
		func(options *guardiansetup.Options) {
			options.ObserveWorker = func(*exec.Cmd) (processidentity.ProcessRef, error) {
				return processidentity.ProcessRef{}, observeErr
			}
		})
	if err := f.waitRun(t); !errors.Is(err, observeErr) {
		t.Fatalf("Run error = %v, want observation failure", err)
	}
	aborts, unwaited := f.worker.Aborts()
	if len(aborts) != 0 || len(unwaited) != 1 || unwaited[0] != 303 {
		t.Fatalf("worker aborts = %v unwaited kills = %v, want one kill of the started child", aborts, unwaited)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "worker-kill-unwaited", "worker-wait", "worker-exited", "worker-wait-record", "release")
}

// A worker whose identity cannot be tracked was never acknowledged; the
// guardian aborts it by exact identity instead of waiting on it forever.
func TestLifetimeGuardianAbortsUntrackedWorker(t *testing.T) {
	trackErr := errors.New("worker anchor rejected")
	f := newLifetimeGuardianTestFixtureWithOptions(t, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil,
		func(scope *scopefixture.Scope) { scope.SetTrackErr(trackErr) },
		nil)
	if err := f.waitRun(t); !errors.Is(err, trackErr) {
		t.Fatalf("Run error = %v, want track failure", err)
	}
	aborts, unwaited := f.worker.Aborts()
	if len(aborts) != 1 || aborts[0].PID() != 303 || len(unwaited) != 0 {
		t.Fatalf("worker aborts = %v unwaited kills = %v, want one exact abort", aborts, unwaited)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "scope-track-worker", "worker-abort", "worker-exited", "worker-wait-record", "release")
}

// A failed abort is retried while the Wait is bounded by the finalization
// backoff, so a transient failure cannot hold the owner lease and scope.
func TestLifetimeGuardianRetriesFailedAbortOfWorkerWithoutHello(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
			t, t.Context(), start.Add(lifetimeGuardianScenarioBudget), nil,
			lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil,
			func(options *guardiansetup.Options) {
				options.Deadline = start.Add(time.Minute)
				options.Now = time.Now
			},
		)
		transient := errors.New("transient abort failure")
		f.worker.FailAborts(transient, transient)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		err := f.waitRun(t)
		if !errors.Is(err, errLifetimeGuardianDeadline) || errors.Is(err, transient) {
			t.Fatalf("Run error = %v, want the deadline without the resolved abort failure", err)
		}
		if aborts, unwaited := f.worker.Aborts(); len(aborts) != 3 || len(unwaited) != 0 {
			t.Fatalf("worker aborts = %d unwaited kills = %v, want three attempts", len(aborts), unwaited)
		}
		guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "worker-abort", "worker-exited", "worker-wait-record", "release")
	})
}

// A worker whose tracking failed during startup is aborted through the same
// retrying wait, so one failed abort cannot block startup cleanup forever.
func TestLifetimeGuardianRetriesFailedAbortOfUntrackedWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		trackErr := errors.New("worker anchor rejected")
		transient := errors.New("transient abort failure")
		failures := 1
		f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
			t, t.Context(), time.Now().Add(lifetimeGuardianScenarioBudget), nil,
			lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil,
			func(scope *scopefixture.Scope) { scope.SetTrackErr(trackErr) },
			func(options *guardiansetup.Options) {
				abort := options.AbortWorker
				options.AbortWorker = func(ctx context.Context, ref processidentity.ProcessRef) error {
					if failures > 0 {
						failures--
						return transient
					}
					return abort(ctx, ref)
				}
			})
		if err := f.waitRun(t); !errors.Is(err, trackErr) || errors.Is(err, transient) {
			t.Fatalf("Run error = %v, want the track failure without the resolved abort failure", err)
		}
		aborts, unwaited := f.worker.Aborts()
		if len(aborts) != 1 || aborts[0].PID() != 303 || len(unwaited) != 0 || failures != 0 {
			t.Fatalf("worker aborts = %v unwaited kills = %v failures left = %d, want one retried exact abort", aborts, unwaited, failures)
		}
		guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "scope-track-worker", "worker-abort", "worker-exited", "worker-wait-record", "release")
	})
}
