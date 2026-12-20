package testsupport

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func WriteFence(t *testing.T, ctx context.Context, root string, binding supervisorref.SupervisorRef, from restartstate.RuntimeRestartReference) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(binding.ConfigPath), 0o700); err != nil {
		t.Fatal(err)
	}
	type restartRecord struct {
		From            restartstate.RuntimeRestartReference `json:"from"`
		Binding         supervisorref.SupervisorRef          `json:"binding"`
		Phase           restartstate.RuntimeRestartPhase     `json:"phase"`
		OldPID          int                                  `json:"old_pid"`
		OldProcessStart string                               `json:"old_process_start"`
	}
	// Journal data only; the recorded identity has no native daemon behind it.
	data, err := controlrecord.MarshalCanonical(struct {
		SchemaVersion int           `json:"schema_version"`
		Restart       restartRecord `json:"runtime_restart"`
	}{SchemaVersion: task.SchemaVersion, Restart: restartRecord{
		From:    from,
		Binding: binding, Phase: restartstate.RuntimeRestartRequested, OldPID: 101, OldProcessStart: "recorded-only",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(binding.ConfigPath), "bootstrap.pending"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if pending, readErr := restartview.Pending(ctx, root); readErr != nil || !pending {
		t.Fatalf("invalid runtime fence fixture: pending=%t err=%v", pending, readErr)
	}
}
