package nativecli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// The common CLI fixture requires a complete generation for ordinary daemon
// cleanup. An expected pre-Start failure can retain only a drain. Release the
// exact owned resident, require its actual process/Wait closure, and require
// native endpoint/PID absence before allowing that fixture to remove its root.
// A still-running recovery daemon keeps the resident alive and retains files.
func (f *Fixture) CloseQuietDrain(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		t.Errorf("cold fixture cleanup metadata unavailable: %v", err)
		return
	}
	defer func() {
		if reader != nil {
			if closeErr := reader.Close(); closeErr != nil {
				t.Errorf("cold fixture cleanup reader close: %v", closeErr)
			}
		}
	}()
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		t.Errorf("cold fixture cleanup pin: %v", err)
		return
	}
	_, pending, err := upgradeview.Observe(ctx, pin, "")
	if err != nil || !pending {
		return // Complete generations retain the common fixture's full cleanup.
	}
	if len(f.startups) != 1 {
		t.Error("pending cold fixture has an unclassified owner inventory; retaining root")
		return
	}
	stopped, err := ownershutdown.StopOwnerServingAt(ctx, reader, f.startups[0])
	if err != nil || stopped.State != ownerstatus.OwnerServingReleased {
		t.Errorf("pending cold fixture owner release: %v", err)
		return
	}
	closed, err := ownerstatus.WaitOwnerProcessClosed(ctx, reader, f.startups[0])
	if err != nil || closed.ProcessClosure != ownerstatus.OwnerProcessClosed {
		t.Errorf("pending cold fixture actual Wait owner closure: %v", err)
		return
	}
	for _, name := range []string{"pueue.pid", "pueue.sock"} {
		if _, statErr := os.Lstat(filepath.Join(f.root, ".supervisor", "run", name)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("pending cold fixture retained native endpoint metadata: %s", name)
			return
		}
	}
	closeErr := reader.Close()
	reader = nil
	if closeErr != nil {
		t.Errorf("cold fixture cleanup reader close: %v", closeErr)
		return
	}
	f.started = false // Exact process and its owned Waits are proven closed.
}

func (f *Fixture) StopOriginal(t *testing.T, ctx context.Context) processidentity.ProcessRef {
	t.Helper()
	target, err := pueue.ObservePrivateExecutionTarget(ctx, f.root, pueue.Options{Environment: f.environment})
	if err != nil || target.State() != pueue.ExecutionTargetRunning {
		t.Fatalf("original daemon target unverified: state=%v err=%v", target.State(), err)
	}
	original, err := processidentity.NewProcessRef(target.PID(), target.StartToken())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.shutdownDaemon(ctx, target); err != nil {
		t.Fatalf("canonical original daemon shutdown/closure failed: %v", err)
	}
	return original
}
