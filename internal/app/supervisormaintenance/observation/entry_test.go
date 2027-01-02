package observation_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/presentation"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/observation"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisortransition"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	upgradediagnostic "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const message = `task entry "odd\nname" at tasks/odd\nname`

// observeOdd runs the maintenance observation of supervisor status over a root
// whose tasks folder holds a directory that Delegate did not make.
func observeOdd(t *testing.T) (*taskdir.Store, controlresponse.Envelope, error) {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	if err := os.MkdirAll(filepath.Join(store.Root, "tasks", "odd\nname"), 0o700); err != nil {
		t.Fatal(err)
	}
	response := supervisorview.New("status")
	binding, _ := generation.WriteUpgradeGeneration(t, store)
	return store, response, observation.Observe(t.Context(), store, binding, nil, response.SupervisorControl)
}

// Status, migration and upgrade all name the same entry, in JSON and in text,
// and say what to do. None shows where the state root is.
func TestSupervisorRepliesNameTheRefusedEntry(t *testing.T) {
	store, status, refused := observeOdd(t)
	if refused == nil {
		t.Fatal("a directory that may hide work did not stop the observation")
	}
	before := errors.Join(infraprotocol.ErrOwnerRequest, pueue.ErrPrivateSupervisorMigrationBusy)
	for name, reply := range map[string]func() (controlresponse.Envelope, int, error){
		"status": func() (controlresponse.Envelope, int, error) {
			response, code, err := supervisorview.Maintenance(status, "Supervisor maintenance evidence could not be read.", refused)
			if reason := response.SupervisorControl.ReasonCode; reason != "state_entry_unexpected" {
				t.Errorf("reason = %q", reason)
			}
			return response, code, err
		},
		"migrate": func() (controlresponse.Envelope, int, error) {
			return supervisormigration.Failure(supervisorview.New("migrate"), refused)
		},
		// The owner runs elsewhere and hides its cause. The diagnostic that
		// follows here finds the entry.
		"migrate through the owner": func() (controlresponse.Envelope, int, error) {
			result, code, err := supervisormigration.Failure(supervisorview.New("migrate"), before)
			return result, code, supervisortransition.FinishDiagnostic(result.SupervisorControl, err, status.SupervisorControl, refused, before)
		},
		"upgrade": func() (controlresponse.Envelope, int, error) {
			result := supervisorview.New("ensure-owner")
			code, err := upgradediagnostic.ApplyDiagnostic(result.SupervisorControl, 3, before, status.SupervisorControl, refused)
			return result, code, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			response, code, err := reply()
			for _, asJSON := range []bool{true, false} {
				var stdout, stderr bytes.Buffer
				exit := presentation.Write(commandinput.Values{Command: "supervisor", JSON: asJSON}, presentation.Outcome{Response: response, Code: code, Err: err}, &stdout, &stderr)
				shown := stdout.String() + stderr.String()
				if exit != 1 || strings.Contains(shown, store.Root) || !strings.Contains(shown, "check_root") {
					t.Fatalf("exit %d, JSON %t: %s", exit, asJSON, shown)
				}
				if asJSON {
					requireNamedJSON(t, stdout.Bytes())
				} else if !strings.Contains(shown, message) || !strings.Contains(shown, `entry="tasks/odd\nname"`) || !strings.Contains(shown, "move it out of the state root") {
					t.Fatalf("text does not name the entry: %s", shown)
				}
			}
		})
	}
}

func requireNamedJSON(t *testing.T, output []byte) {
	t.Helper()
	var reply struct {
		Error      string `json:"error"`
		Supervisor struct {
			NextAction   string            `json:"next_action"`
			FirstBlocker map[string]string `json:"first_blocker"`
		} `json:"supervisor_control"`
	}
	if err := json.Unmarshal(output, &reply); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"kind": "root", "entry": `tasks/odd\nname`, "reason_code": "state_entry_unexpected", "next_action": "check_root"}
	blocker := reply.Supervisor.FirstBlocker
	if len(blocker) != len(want) || reply.Supervisor.NextAction != "stop_and_report" || !strings.Contains(reply.Error, message) {
		t.Fatalf("reply does not name the entry: %s", output)
	}
	for field, value := range want {
		if blocker[field] != value {
			t.Fatalf("blocker %s = %q, want %q", field, blocker[field], value)
		}
	}
}

// Moving the entry away would not correct another fault, so a reply about both
// keeps the general reason.
func TestSupervisorStatusKeepsTheGeneralReasonBesideAnotherFault(t *testing.T) {
	_, status, refused := observeOdd(t)
	response, code, err := supervisorview.Maintenance(status, "Supervisor maintenance evidence could not be read.", errors.Join(refused, io.ErrClosedPipe))
	control := response.SupervisorControl
	if code != 1 || strings.Contains(err.Error(), "odd") || strings.HasPrefix(control.ReasonCode, "state_entry_") {
		t.Fatalf("a joined fault was reported as the entry alone: %+v, %v", control, err)
	}
	migrated, code, err := supervisormigration.Failure(supervisorview.New("migrate"), errors.Join(refused, io.ErrClosedPipe))
	if code != 1 || strings.Contains(err.Error(), "odd") {
		t.Fatalf("migration named the entry alone: exit %d, %v", code, err)
	}
	if blocker := migrated.SupervisorControl.FirstBlocker; blocker.Entry != "" || blocker.ReasonCode != "maintenance_evidence_fault" {
		t.Fatalf("migration blamed the entry alone: %+v", blocker)
	}
}

// Supervisor maintenance reads the same four folders as doctor. Work in the
// queue does not hide which entry is to blame.
func TestMaintenanceNamesAnEntryInEveryListedFolder(t *testing.T) {
	queued := []queuestatus.Job{{ID: 1, State: queueprotocol.StateQueued}}
	for _, folder := range []string{"tasks", "inspections", "workspace-operations", "workspaces"} {
		t.Run(folder+"/idle", func(t *testing.T) { requireFolderNamed(t, folder, nil, "none") })
		t.Run(folder+"/queued work", func(t *testing.T) { requireFolderNamed(t, folder, queued, "present") })
	}
}

func requireFolderNamed(t *testing.T, folder string, jobs []queuestatus.Job, active string) {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	if err := os.MkdirAll(filepath.Join(store.Root, folder, "odd"), 0o700); err != nil {
		t.Fatal(err)
	}
	binding, _ := generation.WriteUpgradeGeneration(t, store)
	response := supervisorview.New("status")
	control := response.SupervisorControl
	err := observation.Observe(t.Context(), store, binding, jobs, control)
	want := maintenance.MaintenanceBlocker{Kind: "root", Entry: folder + "/odd", ReasonCode: "state_entry_unexpected", NextAction: "check_root"}
	if err == nil || control.FirstBlocker == nil || *control.FirstBlocker != want {
		t.Fatalf("error %v, blocker %+v, want %+v", err, control.FirstBlocker, want)
	}
	if control.MigrationReadiness != "unknown" || control.ActiveWork != active {
		t.Fatalf("readiness %q, active work %q", control.MigrationReadiness, control.ActiveWork)
	}
	_, code, err := supervisorview.Maintenance(response, "Supervisor maintenance evidence could not be read.", err)
	if code != 1 || control.ReasonCode != want.ReasonCode || !strings.Contains(err.Error(), want.Entry) {
		t.Fatalf("exit %d, reason %q, message %v", code, control.ReasonCode, err)
	}
}
