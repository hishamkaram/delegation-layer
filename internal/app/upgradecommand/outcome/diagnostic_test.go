package outcome_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestUpgradeOwnerFailureFactReachesPublicDiagnostic(t *testing.T) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeFault, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, FailureFact: infraupgrade.UpgradeFailureFact{
		ResourceKind: "inspection", ResourceID: taskids.First, FactKind: "evidence_record", Name: ".operation.lock", ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence",
	}}
	result := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "supervisor", &result.Response, result.Err); err != nil {
		t.Fatal(err)
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if result.Code != 1 || response.ControlFact == nil || response.ControlFact.Name != ".operation.lock" || response.ControlFact.ResourceID != taskids.First || response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("owner diagnostic was lost: %s", output.Bytes())
	}
}
