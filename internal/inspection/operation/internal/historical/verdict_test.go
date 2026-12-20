package historical_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Historical exit evidence whose worker observation names another row than
// its receipt is an evidence fault only once proven. The observation's second proof is the latest before that
// verdict; once it fails, the verdict is withheld.
func TestHistoricalExitForAnotherRowIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	store, id := loadMaintenanceFixture(t, filepath.Join("testdata", "upgrade-maintenance", "legacy-complete-1"))
	dir := filepath.Join(store.Root, "inspections", id)
	path := filepath.Join(dir, recordname.WorkerObservation)
	raw, err := os.ReadFile(path)
	opfixture.Must(t, err)
	var observation map[string]any
	opfixture.Must(t, json.Unmarshal(raw, &observation))
	numeric, ok := observation["numeric_task_id"].(float64)
	if !ok {
		t.Fatalf("fixture worker observation has no numeric task id: %v", observation["numeric_task_id"])
	}
	observation["numeric_task_id"] = numeric + 1
	data, err := controlrecord.MarshalCanonical(observation)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(path, data, 0o600))
	journaltest.RequireVerdictOnlyOnceProven(t, store, dir, 2, task.ErrEvidenceFault, func() error {
		return opjournal.ObserveMaintenanceContext(t.Context(), store, id, settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, func(opjournal.MaintenanceObservation) error {
			t.Fatal("unproven historical evidence reached the maintenance consumer")
			return nil
		})
	})
}
