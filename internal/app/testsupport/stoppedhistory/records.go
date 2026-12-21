package stoppedhistory

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Completed historical records are immutable DATA fixtures, not observations
// that a fabricated predecessor ran or closed. Only the actual current daemon
// is started, observed, stopped and joined by this test's lifetime owner.
func Seed(t *testing.T, ctx context.Context, store *taskdir.Store, current supervisorref.SupervisorRef, running pueue.ExecutionTarget) supervisorref.SupervisorRef {
	t.Helper()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	legacy := current
	legacy.ClientExecutable = filepath.Join(filepath.Dir(store.Root), "removed-installation", "pueue")
	legacy.DaemonExecutable = filepath.Join(filepath.Dir(legacy.ClientExecutable), "pueued")
	legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("historical installed callback config fixture"))
	legacy.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("historical resolved callback config fixture"))
	if err = supervisorref.ValidateFreshSupervisorRef(legacy); err != nil {
		t.Fatal(err)
	}
	root := map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}
	record := func(predecessor supervisorref.SupervisorRef, op, mode string, oldPID, newPID int, oldStart, newStart string) map[string]any {
		return map[string]any{"schema_version": task.SchemaVersion, "legacy": stoppedMigrationDaemonIdentity(predecessor), "successor": stoppedMigrationDaemonIdentity(current), "legacy_pid": oldPID, "legacy_process_start": oldStart, "legacy_shutdown_requested": true, "legacy_shutdown_dispatched": true, "legacy_stopped": true, "upgrade_generation": map[string]any{"operation_id": op, "root": root, "predecessor": predecessor, "mode": mode, "target": current, "legacy_boot_id": boot, "accepted_start": true, "successor_boot_id": boot, "successor_pid": newPID, "successor_process_start": newStart, "completed": true}}
	}
	op1, op2 := "upgrade-v1:"+strings.Repeat("1", 32), "upgrade-v1:"+strings.Repeat("2", 32)
	history := map[string]any{"schema_version": task.SchemaVersion, "migrations": []any{record(legacy, op1, "reactive", 123, 124, "fixture-historical-legacy", "fixture-historical-successor"), record(current, op2, "operation_required", 124, running.PID(), "fixture-historical-successor", running.StartToken())}}
	data, err := controlrecord.MarshalCanonical(history)
	if err != nil {
		t.Fatal(err)
	}
	err = pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		if writeErr := os.WriteFile(filepath.Join(store.Root, ".supervisor", "migration-history.json"), data, 0o600); writeErr != nil {
			return writeErr
		}
		active, found, resolveErr := generationhistory.ResolveWithLock(locked, store.Root, legacy)
		if resolveErr != nil || !found || active != current {
			return prooferr.Classify(queueprotocol.ErrBinding, resolveErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("completed historical fixture failed canonical validation: %v", err)
	}
	return legacy
}

func stoppedMigrationDaemonIdentity(binding supervisorref.SupervisorRef) map[string]any {
	return map[string]any{"executable": binding.DaemonExecutable, "executable_identity": binding.ExecutableIdentity, "config_path": binding.ConfigPath, "config_digest": binding.ConfigDigest, "resolved_config_sha256": binding.ResolvedConfigSHA256, "endpoint": binding.Endpoint}
}

func InspectionRecords(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "inspection-group") {
			continue
		}
		err = filepath.WalkDir(filepath.Join(root, entry.Name()), func(path string, item fs.DirEntry, walkErr error) error {
			if walkErr != nil || item.IsDir() {
				return walkErr
			}
			data, readErr := os.ReadFile(path)
			if readErr == nil {
				records[path] = string(data)
			}
			return readErr
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return records
}
