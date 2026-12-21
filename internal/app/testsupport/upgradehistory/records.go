package upgradehistory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func WriteBroken(t *testing.T, root, name string) {
	t.Helper()
	base := filepath.Join(root, ".supervisor")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	path, data := filepath.Join(base, "migration-history.json"), []byte("{broken")
	if name == "orphan daemon" {
		path = filepath.Join(base, "daemon.identity.json")
		data = []byte(`{"executable":"/installed/pueued","executable_identity":"installed-path-v1"}`)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Strictly validated historical DATA. No process is created or closed by this
// helper; actual bound daemon custody is exercised by the Native CLI fixture.
func WriteCompletedInspection(t *testing.T, store *taskdir.Store, legacy, target supervisorref.SupervisorRef) infraupgrade.UpgradeOperationID {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	operation := infraupgrade.UpgradeOperationID("upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	record := map[string]any{
		"schema_version": task.SchemaVersion, "legacy": generationrecord.IdentityFor(legacy), "successor": generationrecord.IdentityFor(target),
		"legacy_pid": 101, "legacy_process_start": "historical-predecessor", "legacy_shutdown_requested": true, "legacy_shutdown_dispatched": true, "legacy_stopped": true,
		"upgrade_generation": map[string]any{"operation_id": operation, "root": map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}, "predecessor": legacy, "mode": "operation_required", "target": target, "legacy_boot_id": boot, "accepted_start": true, "successor_boot_id": boot, "successor_pid": 102, "successor_process_start": "historical-successor", "completed": true},
	}
	data, err := controlrecord.MarshalCanonical(map[string]any{"schema_version": task.SchemaVersion, "migrations": []any{record}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, ".supervisor", "migration-history.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return operation
}
