package nativecli

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
)

// This test runs the public compiled CLI and runner. No fixture host, generation
// guard or Wait registry participates in the operation. Cleanup alone borrows
// the production read/control APIs for the creator's unique root.
func TestSupervisorRuntimeRestartPublicCLINative(t *testing.T) {
	clientPath, daemonPath := nativepair.Require(t)
	fixture := New(t, clientPath, daemonPath, filepath.Join("..", "..", "..", ".."))
	fixture.Build(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	fixture.EnsureOwner(t, ctx)
	original := runtimeRestartCLIIncarnation{startup: fixture.Preflight(t, ctx), daemon: fixture.ExecutionTarget(t, ctx)}
	binding := fixture.Binding(t)
	completed := fixture.restart(t, ctx, original.startup)
	successor := fixture.verifyRestart(t, ctx, original, completed)
	fixture.verifyReplay(t, ctx, original, successor)
	if after := fixture.Binding(t); after != binding {
		t.Fatal("public runtime restart changed the full logical binding")
	}
	t.Log("actual CLI ensure-owner, native custody, exact restart/replay and original resident/daemon closure verified; no provider task launched")
}
