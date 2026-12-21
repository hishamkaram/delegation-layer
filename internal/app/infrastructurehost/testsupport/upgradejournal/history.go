package upgradejournal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These canonical retained-history inputs prove replay/selection only. They
// never claim actual daemon birth or closure; owner lifetime tests are separate.

func CompletedAndDraining(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef) (taskdir.RootPin, infraupgrade.UpgradeOperationID, infraupgrade.UpgradeOperationID) {
	t.Helper()
	pin, a := CompletionTail(t, store, binding)
	base := filepath.Dir(binding.ConfigPath)
	b := infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("8", 32))
	data, err := controlrecord.MarshalCanonical(map[string]any{"schema_version": task.SchemaVersion, "drain_v1": map[string]any{"root": map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}, "predecessor": binding, "operation_id": b, "mode": "operation_required", "phase": "draining"}})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(base, "bootstrap.pending"), data)
	observed, found, err := upgradeview.Observe(t.Context(), pin, upgradestate.UpgradeOperationID(a))
	if err != nil || !found || !observed.Completed {
		t.Fatalf("invalid retained fixture A: %+v %t %v", observed, found, err)
	}
	return pin, a, b
}

// CompletionTail leaves A at the production commit's
// history-written, drain-held point: the completed migration is published in
// history while A's own drain is not yet cleared.
func CompletionTail(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef) (taskdir.RootPin, infraupgrade.UpgradeOperationID) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	a := Pending(t, pin, binding, Predecessor(t, binding))
	base := filepath.Dir(binding.ConfigPath)
	data, err := os.ReadFile(filepath.Join(base, "migration.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err = json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	record["legacy_stopped"] = true
	generation, ok := record["upgrade_generation"].(map[string]any)
	if !ok {
		t.Fatal("missing fixture generation")
	}
	generation["accepted_start"], generation["completed"] = true, true
	generation["successor_boot_id"] = generation["legacy_boot_id"]
	generation["successor_pid"], generation["successor_process_start"] = self.PID(), self.StartToken()
	data, err = controlrecord.MarshalCanonical(map[string]any{"schema_version": task.SchemaVersion, "migrations": []any{record}})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(base, "migration-history.json"), data)
	if err = os.Remove(filepath.Join(base, "migration.json")); err != nil {
		t.Fatal(err)
	}
	return pin, infraupgrade.UpgradeOperationID(a)
}
