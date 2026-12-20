package upgradereplay_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/savedfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgradereplay"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestUpgradeCompletionObserverLetsExactDrainReachOwner(t *testing.T) {
	f := savedfixture.New(t, infrabinding.SavedBindingTaskMetadata, true)
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(f.Store.Root, ".supervisor")
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	op := infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("9", 32))
	data, err := controlrecord.MarshalCanonical(map[string]any{"schema_version": task.SchemaVersion, "drain_v1": map[string]any{"root": map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}, "predecessor": f.Binding, "operation_id": op, "mode": "operation_required", "phase": "draining"}})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(base, "bootstrap.pending"), data)
	observed, terminal, err := upgradereplay.Observe(t.Context(), pin, op)
	if err != nil || terminal || observed.OperationID != upgradestate.UpgradeOperationID(op) || observed.Phase != upgradestate.UpgradeDraining {
		t.Fatalf("exact draining completion was short-circuited before its owner: terminal=%t observed=%+v err=%v", terminal, observed, err)
	}
}
