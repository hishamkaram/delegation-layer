package upgradejournal

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Accepted(t *testing.T, pin taskdir.RootPin, predecessor, target supervisorref.SupervisorRef, birth processidentity.ProcessRef) upgradestate.UpgradeOperationID {
	t.Helper()
	operation := Pending(t, pin, predecessor, Predecessor(t, predecessor))
	base := filepath.Dir(predecessor.ConfigPath)
	for _, name := range []string{"bootstrap.pending", "migration.json"} {
		var record map[string]any
		if err := json.Unmarshal(testfile.Read(t, filepath.Join(base, name)), &record); err != nil {
			t.Fatal(err)
		}
		if name == "bootstrap.pending" {
			drain, ok := record["drain_v1"].(map[string]any)
			if !ok {
				t.Fatal("missing canonical fixture Drain")
			}
			drain["selected_pair"] = map[string]any{"client_executable": target.ClientExecutable, "daemon_executable": target.DaemonExecutable}
		} else {
			generation, ok := record["upgrade_generation"].(map[string]any)
			if !ok {
				t.Fatal("missing canonical fixture migration generation")
			}
			successor, ok := record["successor"].(map[string]any)
			if !ok {
				t.Fatal("missing canonical fixture successor")
			}
			successor["executable"] = target.DaemonExecutable
			record["legacy_stopped"] = true
			generation["target"], generation["accepted_start"] = target, true
			generation["successor_pid"], generation["successor_process_start"] = birth.PID(), birth.StartToken()
			generation["successor_boot_id"] = generation["legacy_boot_id"]
		}
		data, err := controlrecord.MarshalCanonical(record)
		if err != nil {
			t.Fatal(err)
		}
		testfile.Write(t, filepath.Join(base, name), data)
	}
	observed, found, err := upgradeview.Observe(t.Context(), pin, operation)
	if err != nil || !found || observed.Completed || observed.Phase != upgradestate.UpgradeMigrating {
		t.Fatalf("accepted-target fixture did not validate through canonical reader: %+v found=%t err=%v", observed, found, err)
	}
	if _, found, err = generationhistory.ObservePrivateMigrationPhase(pin.Root()); err != nil || !found {
		t.Fatalf("accepted-target migration fixture did not validate: found=%t err=%v", found, err)
	}
	return operation
}
