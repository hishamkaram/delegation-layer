package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPrivateCleanupSharesStableGenerationLease(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = allowSuccessfulCleanupForTest
	held := supervisorLeaseTestHold(t, fixture.StateRoot, WithSupervisorLease)
	startPrivateMaintenancePass(t, client, func() {}).requireCompleted(t)
	assertCleanupTestRemoval(t, fixture.StateRoot, true)
	held.finish(t)
}

func TestPrivateCleanupWaitsForQueueIdentity(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = allowSuccessfulCleanupForTest
	scope := newTestCallScope(t, client.options)
	released, release := scope.barrier()
	entered := make(chan struct{})
	lease := startQueueIdentityLease(scope, client, func(context.Context) error {
		close(entered)
		<-released
		return nil
	})
	awaitEntry(scope, entered, lease, "hold queue identity")
	pass := startPrivateMaintenancePass(t, client, release)
	select {
	case <-pass.done:
		t.Fatalf("cleanup crossed an active queue identity lease: %v", pass.err)
	case <-time.After(100 * time.Millisecond):
	}
	assertCleanupTestRemoval(t, fixture.StateRoot, false)
	release()
	awaitLockCall(scope, lease, "release queue identity")
	pass.requireCompleted(t)
	assertCleanupTestRemoval(t, fixture.StateRoot, true)
}

func TestPrivateCleanupDefersToExclusiveGenerationTransition(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = allowSuccessfulCleanupForTest
	held := supervisorLeaseTestHold(t, fixture.StateRoot, WithBootstrapLock)
	var queries atomic.Int32
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" {
			queries.Add(1)
		}
	}
	// The pass wins its maintenance election; the held generation lease still prevents observation.
	electionSkipped, err := startPrivateMaintenancePass(t, client, func() {}).result(t)
	if electionSkipped || err != nil || queries.Load() != 0 {
		t.Fatalf("cleanup crossed a generation transition: election-skipped=%t queries=%d err=%v", electionSkipped, queries.Load(), err)
	}
	assertCleanupTestRemoval(t, fixture.StateRoot, false)
	held.finish(t)
	startPrivateMaintenancePass(t, client, func() {}).requireCompleted(t)
	assertCleanupTestRemoval(t, fixture.StateRoot, true)
}

func TestPrivateCleanupPendingQueryRetainsLease(t *testing.T) {
	scenario := newPrivateTerminalTriggerScenario(t, "cleanup-query", true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pass := startPrivateMaintenancePassContext(t, ctx, scenario.client, func() { scenario.releaseStatus(t) })
	waitForPrivateFixtureMarker(t, scenario.startedPath)
	cancel()
	_, err := pass.result(t)
	pending := transport.PendingHandles(err)
	if len(pending) == 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled cleanup query lost pending ownership: %v", err)
	}
	supervisorLeaseTestBlocked(t, scenario.fixture.StateRoot, WithBootstrapLock)
	assertCleanupTestRemoval(t, scenario.fixture.StateRoot, false)
	scenario.releaseStatus(t)
	for _, handle := range pending {
		transporttest.WaitPending(t, handle)
	}
	if closeErr := scenario.client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	supervisorLeaseTestEnters(t, scenario.fixture.StateRoot, WithBootstrapLock)
	if scenario.statusCommands.Load() != 1 || scenario.removeCommands.Load() != 0 {
		t.Fatalf("pending cleanup commands: status=%d remove=%d", scenario.statusCommands.Load(), scenario.removeCommands.Load())
	}
}

func TestPrivateCleanupRejectsUnsafeGenerationBeforeObservation(t *testing.T) {
	for _, kind := range []string{"unprotected lock", "unreadable binding"} {
		t.Run(kind, func(t *testing.T) {
			fixture, client := newMaintenanceProbeFixture(t)
			client.options.SuccessfulCleanupAuthorizer = allowSuccessfulCleanupForTest
			path := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "bootstrap.lock")
			want := protocol.ErrConfiguration
			if kind == "unprotected lock" {
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				path = identityrecord.BindingPath(fixture.StateRoot)
				writePrivateTestFile(t, path, "{")
				want = protocol.ErrBinding
			}
			var queries atomic.Int32
			client.options.Observer = func(event protocol.CommandEvent) {
				if event.Stage == "entry" {
					queries.Add(1)
				}
			}
			_, err := startPrivateMaintenancePass(t, client, func() {}).result(t)
			if !errors.Is(err, want) || queries.Load() != 0 {
				t.Fatalf("unsafe generation reached cleanup: queries=%d err=%v, want %v", queries.Load(), err, want)
			}
			assertCleanupTestRemoval(t, fixture.StateRoot, false)
			assertCleanupGenerationFixtureUnchanged(t, path, kind)
		})
	}
}

func assertCleanupGenerationFixtureUnchanged(t *testing.T, path, kind string) {
	t.Helper()
	if kind == "unprotected lock" {
		info, statErr := os.Lstat(path)
		if statErr != nil || info.Mode().Perm() != 0o644 {
			t.Fatalf("refusal changed unsafe lock: %v", statErr)
		}
	} else if got := string(fixturefiles.Read(t, path)); got != "{" {
		t.Fatalf("refusal changed published binding: %q", got)
	}
}

// Generation refusal must remain an error even when the queue is empty.
func TestPrivateCleanupRejectsUnreadableGenerationWithNoRows(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	writeCleanupTestRows(t, fixture.StateRoot, nil)
	client.options.SuccessfulCleanupAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		t.Error("unreadable generation reached authorization")
		return PrivateQueueCleanupPlan{}, ErrCleanupAuthorization
	}
	writePrivateTestFile(t, identityrecord.BindingPath(fixture.StateRoot), "{")
	_, err := startPrivateMaintenancePass(t, client, func() {}).result(t)
	if !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("empty queue hid generation refusal: %v", err)
	}
	assertCleanupTestRemoval(t, fixture.StateRoot, false)
}
