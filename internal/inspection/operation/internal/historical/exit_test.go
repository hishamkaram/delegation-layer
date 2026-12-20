package historical_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestHistoricalMaintenanceUsesSavedExitWithoutOwnerOrQueue(t *testing.T) {
	for _, name := range []string{"legacy-complete-1", "legacy-complete-2", "legacy-complete-3", "legacy-complete-4", "legacy-complete-5"} {
		t.Run(name, func(t *testing.T) {
			store, id := loadMaintenanceFixture(t, filepath.Join("testdata", "upgrade-maintenance", name))
			before, err := os.ReadDir(filepath.Join(store.Root, "inspections", id))
			opfixture.Must(t, err)
			err = opjournal.ObserveMaintenanceContext(t.Context(), store, id, settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, func(observation opjournal.MaintenanceObservation) error {
				if !observation.HistoricalExit || observation.Permission || observation.Lifetime.OwnerPresent {
					t.Fatalf("unexpected maintenance verdict: historical=%v permission=%v owner=%v", observation.HistoricalExit, observation.Permission, observation.Lifetime.OwnerPresent)
				}
				return nil
			})
			opfixture.Must(t, err)
			after, err := os.ReadDir(filepath.Join(store.Root, "inspections", id))
			opfixture.Must(t, err)
			if len(before) != len(after) {
				t.Fatal("historical observation created evidence")
			}
		})
	}
}

func loadMaintenanceFixture(t *testing.T, source string) (*taskdir.Store, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(source, recordname.Request))
	opfixture.Must(t, err)
	var request contract.RequestRecord
	opfixture.Must(t, json.Unmarshal(raw, &request))
	root := filepath.Join(t.TempDir(), "state")
	opfixture.Must(t, os.MkdirAll(root, 0o700))
	data, err := controlrecord.MarshalCanonical(rootrecord.RootRecord{SchemaVersion: task.SchemaVersion, RootID: request.RootID, CreatedAt: "2026-01-01T00:00:00Z"})
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(filepath.Join(root, "root.json"), data, 0o600))
	opfixture.Must(t, os.WriteFile(filepath.Join(root, ".maintenance.lock"), nil, 0o600))
	store, err := taskdir.InitStore(root)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, store.Close()) })
	dest := filepath.Join(root, "inspections", request.IdentityID())
	opfixture.Must(t, os.MkdirAll(dest, 0o700))
	names, err := os.ReadDir(source)
	opfixture.Must(t, err)
	for _, name := range names {
		if strings.HasPrefix(name.Name(), "._") {
			continue
		}
		if !name.Type().IsRegular() {
			t.Fatalf("unexpected fixture member %s", name.Name())
		}
		data, readErr := os.ReadFile(filepath.Join(source, name.Name()))
		opfixture.Must(t, readErr)
		opfixture.Must(t, os.WriteFile(filepath.Join(dest, name.Name()), data, 0o600))
	}
	op, err := opjournal.LoadOperationContext(t.Context(), store, request.IdentityID())
	opfixture.Must(t, err)
	opfixture.Must(t, op.Close())
	return store, request.IdentityID()
}

func TestPrivateHistoricalMaintenanceDecode(t *testing.T) {
	source := os.Getenv("DELEGATE_PRIVATE_INSPECTION_FIXTURES")
	if source == "" {
		t.Skip("private fixture directory not supplied")
	}
	entries, err := os.ReadDir(source)
	opfixture.Must(t, err)
	checked := 0
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "._") {
			continue
		}
		t.Run(entry.Name(), func(t *testing.T) {
			store, id := loadMaintenanceFixture(t, filepath.Join(source, entry.Name()))
			opfixture.Must(t, opjournal.ObserveMaintenanceContext(t.Context(), store, id, settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, func(opjournal.MaintenanceObservation) error { return nil }))
		})
		checked++
	}
	if checked != 7 {
		t.Fatalf("validated %d journals, expected seven private fixtures", checked)
	}
}

func TestHistoricalMaintenanceRejectsCorruptExitEvidence(t *testing.T) {
	for _, name := range []string{recordname.WorkerObservation, recordname.Completion, recordname.Result, recordname.Receipt} {
		t.Run(name, func(t *testing.T) {
			store, id := loadMaintenanceFixture(t, filepath.Join("testdata", "upgrade-maintenance", "legacy-complete-1"))
			opfixture.Must(t, os.WriteFile(filepath.Join(store.Root, "inspections", id, name), []byte("{"), 0o600))
			err := opjournal.ObserveMaintenanceContext(t.Context(), store, id, settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, func(opjournal.MaintenanceObservation) error {
				t.Fatal("corrupt evidence reached maintenance consumer")
				return nil
			})
			if err == nil || task.RecordAbsent(err) {
				t.Fatalf("corrupt evidence returned %v", err)
			}
		})
	}
}

func TestMaintenanceAutomaticEvidencePrecedesSettlementEligibility(t *testing.T) {
	for _, name := range []string{"legacy-complete-1", "current-unstarted-1"} {
		t.Run(name, func(t *testing.T) {
			store, id := loadMaintenanceFixture(t, filepath.Join("testdata", "upgrade-maintenance", name))
			opfixture.Must(t, opjournal.ObserveMaintenanceContext(t.Context(), store, id, settlementrecord.MaintenanceQueue{}, nativefixture.Observation{Boot: "unrelated-boot", Live: true}, taskdir.ProveControlReads, func(observed opjournal.MaintenanceObservation) error {
				if observed.SettlementEligible || (!observed.HistoricalExit && !observed.Lifetime.PreparationOnly) {
					t.Fatal("automatic evidence acquired settlement requirements")
				}
				return nil
			}))
		})
	}
}
