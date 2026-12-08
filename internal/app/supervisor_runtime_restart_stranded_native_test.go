package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Issue #215 through the actual public CLI and native Pueue: stop-owner
// releases the resident that started the daemon and still holds its sole
// Wait; the next ensure-owner adopts the running daemon over its socket. The
// serving resident must still offer and complete a restart without a reboot,
// after the stranded predecessor and the old daemon are both closed.
func TestSupervisorRuntimeRestartAfterStrandedWaitPublicCLINative(t *testing.T) {
	clientPath, daemonPath := requireRuntimeRestartCLINativeContext(t)
	fixture := newRuntimeRestartCLINative(t, clientPath, daemonPath)
	fixture.build(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	fixture.ensureOwner(t, ctx)
	starter := runtimeRestartCLIIncarnation{startup: fixture.preflight(t, ctx), daemon: fixture.executionTarget(t, ctx)}

	stopped, code, err := fixture.command(ctx, "stop-owner")
	if err != nil || code != 0 || stopped.SupervisorOwner == nil || stopped.SupervisorOwner.State != infrastructure.OwnerServingReleased || stopped.SupervisorOwner.Startup != starter.startup.Startup {
		t.Fatalf("public stop-owner did not release the starter: exit=%d err=%v", code, err)
	}
	if stopped.SupervisorOwner.ProcessClosure != infrastructure.OwnerProcessPending {
		t.Fatalf("released starter did not retain the daemon Wait: %s", stopped.SupervisorOwner.ProcessClosure)
	}
	fixture.ensureOwner(t, ctx)
	adopter := runtimeRestartCLIIncarnation{startup: fixture.preflight(t, ctx), daemon: fixture.executionTarget(t, ctx)}
	if adopter.startup == starter.startup {
		t.Fatal("ensure-owner did not elect a new serving resident")
	}
	if same, sameErr := lifetime.SameProcess(starter.daemon, adopter.daemon); sameErr != nil || !same {
		t.Fatalf("fixture did not adopt the stranded daemon: same=%t err=%v", same, sameErr)
	}

	completed := fixture.restart(t, ctx, adopter.startup)
	successor := fixture.verifyRestart(t, ctx, adopter, completed)
	// Ordering (no daemon_closed or successor Start while the starter lives)
	// is proven in the control package; here only its eventual closure is.
	fixture.assertResidentClosed(t, ctx, starter.startup)
	fixture.verifyReplay(t, ctx, adopter, successor)

	// The successor started its own daemon, so its custody is direct again.
	second := fixture.restart(t, ctx, successor.startup)
	fixture.verifyRestart(t, ctx, successor, second)
	t.Log("stop-owner split, qualified restart, stranded starter and old daemon closure, replay and direct successor restart verified; no provider task launched")
}

func (f *runtimeRestartCLINative) assertResidentClosed(t *testing.T, ctx context.Context, startup infrastructure.RuntimeRestartReference) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	closed, observeErr := infrastructure.ObserveOwnerProcessClosed(ctx, reader, startup.Startup)
	if err = errors.Join(observeErr, reader.Close()); err != nil || closed.ProcessClosure != infrastructure.OwnerProcessClosed {
		t.Fatalf("stranded starter was not closed after the qualified restart: %+v err=%v", closed, err)
	}
}
