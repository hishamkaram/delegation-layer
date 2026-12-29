package guardian

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/ownerfixture"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLifetimeGuardianProofBatchResidesBetweenBatches(t *testing.T) {
	f := newLifetimeGuardianProofBatchFixture(t)
	result := make(chan error, 1)
	done := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(f.backoffRelease) }) }
	t.Cleanup(func() {
		release()
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Error("proof retry did not join after backoff release")
		}
	})
	go func() { defer close(done); result <- f.guardian.persistTermination(t.Context()) }()
	select {
	case err := <-result:
		t.Fatalf("proof retry escaped before the next batch: %v", err)
	case <-f.backoffEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("proof retry did not reach backoff")
	}
	empty, terminate, _ := f.scope.Counts()
	if empty != 6 || terminate != 3 {
		t.Fatalf("first proof batch calls empty=%d terminate=%d, want 6/3", empty, terminate)
	}
	select {
	case err := <-result:
		t.Fatalf("proof retry busy-looped while backoff was held: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if delays := f.timeline.BackoffSnapshot(); len(delays) != 1 || delays[0] != 100*time.Millisecond {
		t.Fatalf("backoff delays = %v, want [100ms]", delays)
	}
	release()
	if err := <-result; err != nil {
		t.Fatalf("proof retry after backoff: %v", err)
	}
	empty, terminate, _ = f.scope.Counts()
	if empty != 7 || terminate != 3 {
		t.Fatalf("next proof batch calls empty=%d terminate=%d, want 7/3", empty, terminate)
	}
}

type lifetimeGuardianProofBatchFixture struct {
	guardian       *Guardian
	scope          *scopefixture.Scope
	timeline       *guardiantimeline.Timeline
	backoffEntered chan struct{}
	backoffRelease chan struct{}
}

func newLifetimeGuardianProofBatchFixture(t *testing.T) *lifetimeGuardianProofBatchFixture {
	t.Helper()
	timeline := &guardiantimeline.Timeline{}
	records := guardianrecordfixture.New(guardianrecordfixture.Script{Timeline: timeline, OwnerKind: lifetimerecord.LifetimeOwnerTask})
	scope := scopefixture.New(lifetime.Ref{}, timeline)
	scope.SetEmptyResults([]bool{false, false, false, false, false, false, true})
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		if err := serverConn.Close(); err != nil {
			t.Error(err)
		}
		if err := clientConn.Close(); err != nil {
			t.Error(err)
		}
	})
	backoffEntered := make(chan struct{})
	backoffRelease := make(chan struct{})
	var backoffOnce sync.Once
	guardian, err := New(guardiansetup.Options{
		RootID:    guardianrecordfixture.RootID,
		TaskID:    guardianrecordfixture.TaskID,
		OwnerKind: lifetimerecord.LifetimeOwnerTask,
		Deadline:  time.Now().Add(time.Hour),
		Records:   records,
		AcquireOwner: func(context.Context) (guardiansetup.Owner, error) {
			return ownerfixture.New(timeline), nil
		},
		ReconcileOwned: func(context.Context) error { return nil },
		Worker:         exec.Command("unused-lifetime-worker"),
		Connection:     serverConn,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			return scope, nil
		},
		FinalizationBackoff: func(ctx context.Context, delay time.Duration) error {
			timeline.AddBackoff(delay)
			backoffOnce.Do(func() { close(backoffEntered) })
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-backoffRelease:
				return nil
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	guardian.scope = scope
	guardian.registrationRecorded = true
	guardian.terminationCause = lifetimerecord.LifetimeTerminationRecovery
	return &lifetimeGuardianProofBatchFixture{
		guardian:       guardian,
		scope:          scope,
		timeline:       timeline,
		backoffEntered: backoffEntered,
		backoffRelease: backoffRelease,
	}
}

func TestLifetimeGuardianResidentProofRetryHoldsAuthority(t *testing.T) {
	backoffEntered := make(chan struct{})
	backoffRelease := make(chan struct{})
	var backoffOnce sync.Once
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		func(scope *scopefixture.Scope) {
			scope.SetEmptyResults([]bool{false, false, false, false, false, false, false, false, false, false})
		},
		func(options *guardiansetup.Options) {
			options.FinalizationBackoff = func(ctx context.Context, _ time.Duration) error {
				backoffOnce.Do(func() { close(backoffEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-backoffRelease:
					return nil
				}
			}
		},
	)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(backoffRelease) }) }
	t.Cleanup(release)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callRefused(t, "close despite a nonempty proof", f.message(guardianwire.Close, 0, 0), guardianwire.CodeTermination)
	f.worker.Release()
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian returned while the next proof batch was blocked: %v", err)
	case <-backoffEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not reach resident proof backoff")
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("resident proof retry released scope: destroy=%d release=%d", destroy, release)
	}
	if guardiantimeline.Index(f.timeline.Snapshot(), "release") >= 0 {
		t.Fatal("resident proof retry released the owner")
	}
	release()
	if err := f.waitRun(t); err == nil {
		t.Fatal("Run lost the original proof failure")
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("resident proof retry disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

func TestLifetimeGuardianRetriesDestroyReleaseAndOwnerPhases(t *testing.T) {
	destroyErr := errors.New("transient destroy failure")
	scopeReleaseErr := errors.New("transient scope release failure")
	ownerReleaseErr := errors.New("transient owner release failure")
	f := newLifetimeGuardianTestFixtureWithScopeSetup(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		func(scope *scopefixture.Scope) {
			scope.SetDestroyErrors([]error{destroyErr, nil})
			scope.SetReleaseErrors([]error{scopeReleaseErr, nil})
		},
	)
	f.owner.SetReleaseErrors([]error{ownerReleaseErr, nil})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("Run with transient cleanup failures: %v", err)
	}
	if destroy, scopeRelease := f.scope.DisposalCounts(); destroy != 2 || scopeRelease != 2 {
		t.Fatalf("cleanup retries = destroy %d scope-release %d, want 2/2", destroy, scopeRelease)
	}
	ownerReleases := f.owner.Releases()
	if ownerReleases != 2 {
		t.Fatalf("owner release calls = %d, want 2", ownerReleases)
	}
	events := f.timeline.Snapshot()
	guardiantimeline.AssertOrder(t, events, "scope-destroy", "scope-release", "release")
}
