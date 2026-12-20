package nativecli

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Issue #215 through the actual public CLI and native Pueue: stop-owner
// releases the resident that started the daemon and still holds its sole
// Wait; the next ensure-owner adopts the running daemon over its socket. The
// serving resident must still offer and complete a restart without a reboot,
// after the stranded predecessor and the old daemon are both closed.
func TestSupervisorRuntimeRestartAfterStrandedWaitPublicCLINative(t *testing.T) {
	clientPath, daemonPath := nativepair.Require(t)
	fixture := New(t, clientPath, daemonPath, filepath.Join("..", "..", "..", ".."))
	fixture.Build(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	fixture.EnsureOwner(t, ctx)
	originalPin := fixture.rootPin
	starter := runtimeRestartCLIIncarnation{startup: fixture.Preflight(t, ctx), daemon: fixture.ExecutionTarget(t, ctx)}

	stopped, code, err := fixture.Command(ctx, "stop-owner")
	if err != nil || code != 0 || stopped.SupervisorOwner == nil || stopped.SupervisorOwner.State != ownerstatus.OwnerServingReleased || stopped.SupervisorOwner.Startup != starter.startup.Startup {
		t.Fatalf("public stop-owner did not release the starter: exit=%d err=%v", code, err)
	}
	if stopped.SupervisorOwner.ProcessClosure != ownerstatus.OwnerProcessPending {
		t.Fatalf("released starter did not retain the daemon Wait: %s", stopped.SupervisorOwner.ProcessClosure)
	}
	fixture.EnsureOwner(t, ctx)
	if fixture.rootPin != originalPin || fixture.rootID != starter.startup.RootID {
		t.Fatal("replacement owner lost the original root identity or cleanup handle")
	}
	adopter := runtimeRestartCLIIncarnation{startup: fixture.Preflight(t, ctx), daemon: fixture.ExecutionTarget(t, ctx)}
	if adopter.startup == starter.startup {
		t.Fatal("ensure-owner did not elect a new serving resident")
	}
	if same, sameErr := processidentity.SameProcess(starter.daemon, adopter.daemon); sameErr != nil || !same {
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

func (f *Fixture) assertResidentClosed(t *testing.T, ctx context.Context, startup infrarestart.RuntimeRestartReference) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	closed, observeErr := ownerstatus.ObserveOwnerProcessClosed(ctx, reader, startup.Startup)
	if err = errors.Join(observeErr, reader.Close()); err != nil || closed.ProcessClosure != ownerstatus.OwnerProcessClosed {
		t.Fatalf("stranded starter was not closed after the qualified restart: %+v err=%v", closed, err)
	}
}
