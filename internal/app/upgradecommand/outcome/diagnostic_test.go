package outcome_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

func TestUpgradeOwnerFailureFactReachesPublicDiagnostic(t *testing.T) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeFault, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, FailureFact: infraupgrade.UpgradeFailureFact{
		ResourceKind: "inspection", ResourceID: taskids.First, FactKind: "evidence_record", Name: ".operation.lock", ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence",
	}}
	response := publicOutcome(t, outcome)
	if response.ControlFact == nil || response.ControlFact.Name != ".operation.lock" || response.ControlFact.ResourceID != taskids.First || response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("owner diagnostic was lost: %+v", response)
	}
	if blocker := response.SupervisorControl.FirstBlocker; blocker != nil {
		t.Fatalf("a fact about other evidence became an entry of the root: %+v", blocker)
	}
}

// The owner sends a refused entry as plain facts. The reply still names the
// entry and says how to correct it.
func TestRefusedEntryOfTheOwnerKeepsItsAdvice(t *testing.T) {
	entry := entryrefusal.Entry{RootID: taskids.First, Folder: "workspaces", Kind: "workspace resource", Name: "odd"}
	for name, fixture := range map[string]struct {
		refused        error
		reason, advice string
	}{
		"unexpected": {entry.Unexpected(nil), "state_entry_unexpected", "move it out of the state root"},
		"unsafe":     {unsafeEntry(t), "state_entry_unsafe", "chmod 700"},
		"unreadable": {entry.Unreadable(fs.ErrPermission), "state_entry_unreadable", "run the command again"},
	} {
		t.Run(name, func(t *testing.T) {
			outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeFault, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, FailureFact: infraupgrade.FailureFact(fixture.refused)}
			if outcome.FailureFact.ReasonCode != fixture.reason {
				t.Fatalf("fact = %+v", outcome.FailureFact)
			}
			response := publicOutcome(t, outcome)
			if response.ControlFact == nil || response.ControlFact.Name != outcome.FailureFact.Name || response.ControlFact.ResourceID != outcome.FailureFact.ResourceID || response.ControlFact.ResourceID == "" {
				t.Fatalf("control fact = %+v", response.ControlFact)
			}
			if !strings.Contains(response.Error, outcome.FailureFact.Name) || !strings.Contains(response.Error, fixture.advice) {
				t.Fatalf("error = %q", response.Error)
			}
			blocker := response.SupervisorControl.FirstBlocker
			if blocker == nil || blocker.Entry != outcome.FailureFact.Name || blocker.ReasonCode != fixture.reason || response.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatalf("control = %+v, blocker = %+v", response.SupervisorControl, blocker)
			}
		})
	}
}

// unsafeEntry is the refusal of a task folder that others can open.
func unsafeEntry(t *testing.T) error {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	folder := filepath.Join(root, "workspaces", taskids.First)
	if err = os.MkdirAll(filepath.Dir(folder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	return store.CheckListingsContext(t.Context())
}

func publicOutcome(t *testing.T, outcome infraupgrade.UpgradeOutcome) controlresponse.Envelope {
	t.Helper()
	result := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "supervisor", &result.Response, result.Err); err != nil {
		t.Fatal(err)
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if result.Code != 1 {
		t.Fatalf("exit %d: %s", result.Code, output.Bytes())
	}
	return response
}
