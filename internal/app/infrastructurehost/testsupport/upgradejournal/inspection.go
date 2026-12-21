package upgradejournal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CompletedInspection(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef) (taskdir.RootPin, infraupgrade.UpgradeOperationID) {
	t.Helper()
	pin, a, _ := CompletedAndDraining(t, store, binding)
	// This helper's B was only historical fixture DATA; it has no native work.
	if err := os.Remove(filepath.Join(store.Root, ".supervisor", "bootstrap.pending")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.Root, ".supervisor", "migration-history.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data, legacy := prependHistoricalInspectionRefresh(t, data, binding)
	testfile.Write(t, path, data)
	control, err := store.OpenInspectionGroup(true)
	if err != nil {
		t.Fatal(err)
	}
	_, putErr := control.Put("request.json", supervisorgeneration.InspectionGroup(store.RootID, legacy))
	if err = errors.Join(putErr, control.Close()); err != nil {
		t.Fatal(err)
	}
	due, err := supervisorgroup.UpgradeInspectionCleanupDue(t.Context(), store, upgradestate.UpgradeOperationID(a))
	if err != nil || !due {
		t.Fatalf("fixture has no completed current cleanup: due=%t err=%v", due, err)
	}
	return pin, a
}

func prependHistoricalInspectionRefresh(t *testing.T, data []byte, binding supervisorref.SupervisorRef) ([]byte, supervisorref.SupervisorRef) {
	t.Helper()
	var history struct {
		SchemaVersion int               `json:"schema_version"`
		Migrations    []json.RawMessage `json:"migrations"`
	}
	if err := json.Unmarshal(data, &history); err != nil {
		t.Fatal(err)
	}
	var prior map[string]json.RawMessage
	if err := json.Unmarshal(history.Migrations[0], &prior); err != nil {
		t.Fatal(err)
	}
	delete(prior, "upgrade_generation")
	var identity map[string]json.RawMessage
	if err := json.Unmarshal(prior["legacy"], &identity); err != nil {
		t.Fatal(err)
	}
	legacy := binding
	legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("prior inspection head"))
	digest, err := json.Marshal(legacy.ConfigDigest)
	identity["config_digest"] = digest
	if err != nil {
		t.Fatal(err)
	}
	prior["legacy"], err = json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	history.Migrations = append([]json.RawMessage{ordinary}, history.Migrations...)
	data, err = controlrecord.MarshalCanonical(history)
	if err != nil {
		t.Fatal(err)
	}
	return data, legacy
}
