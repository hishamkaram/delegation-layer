package diagnostic

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/ownerretry"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
)

func TestRuntimeRestartCLIOwnerUpgradeDiagnostic(t *testing.T) {
	root := strings.Repeat("a", 32)
	for _, reason := range []string{"owner_busy", "owner_refresh_busy", "private_value"} {
		response := supervisorview.New("ensure-owner")
		response.RootID = root
		got := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, response, infraupgrade.UpgradeOutcome{
			Condition: infraupgrade.UpgradeBusy, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending},
			ReasonCode: reason,
		}, nil))
		if got.Code != 3 || got.Err != nil || ownerretry.Repeat(root, got.Response, got.Code, got.Err) {
			t.Fatal("busy upgrade must refuse a clean preflight repeat")
		}
		facts := OwnerFailure(root, got.Response, got.Code, got.Err)
		if reason == "private_value" {
			if strings.Contains(facts, reason) {
				t.Error("unrecognized upgrade reason disclosed")
			}
		} else if !strings.Contains(facts, "reason="+reason) {
			t.Error("public upgrade reason lost", reason)
		}
	}
}

func TestRuntimeRestartCLIOwnerFailureFacts(t *testing.T) {
	const private = "/private/fixture/secret"
	root := strings.Repeat("a", 32)
	response := controlresponse.Envelope{
		SchemaVersion: commandoutput.SchemaVersion, Command: "supervisor", RootID: root,
		SupervisorControl: &controlresponse.SupervisorControl{
			Action: "ensure-owner", State: "blocked", NextAction: "stop_and_report", ReasonCode: "active_work",
			FirstBlocker: &supervisormaintenance.MaintenanceBlocker{},
		},
	}
	got := OwnerFailure(root, response, 3, nil)
	for _, fact := range []string{"exit=3", "root_match=true", "state=blocked", "next=stop_and_report", "reason=active_work", "blocker=true"} {
		if !strings.Contains(got, fact) {
			t.Errorf("missing %s from refused ensure-owner", fact)
		}
	}
	control := response.SupervisorControl
	control.State, control.NextAction, control.ReasonCode = private, private, private
	response.Error, response.RootID = private, private
	got = OwnerFailure(root, response, 1, errors.New(private))
	if strings.Contains(got, private) || !strings.Contains(got, "root_match=false") {
		t.Error("ensure-owner facts disclosed private text or lost root mismatch")
	}
	if !strings.Contains(OwnerFailure(root, controlresponse.Envelope{}, 1, nil), "control=false") {
		t.Error("missing control must remain distinguishable")
	}
}

func TestRuntimeRestartCLIRestartFailureFacts(t *testing.T) {
	original := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	token, err := infrarestart.FormatRuntimeRestartReference(original)
	if err != nil {
		t.Fatal(err)
	}
	rootID := original.RootID
	const private = "/private/fixture/secret"
	response := controlresponse.Envelope{
		SchemaVersion: commandoutput.SchemaVersion, Command: "supervisor", RootID: original.RootID, Error: private,
		SupervisorControl: &controlresponse.SupervisorControl{
			Action: "restart", State: "blocked", NextAction: "retry_later", ReasonCode: "active_work",
			RuntimeRestart: &runtimerestart.Response{FromStartup: token, Phase: infrarestart.RuntimeRestartRequested},
		},
	}
	facts := RestartFailure(rootID, original, response, errors.New(private))
	want := RestartFacts{
		PublicCause: "unclassified", Action: "restart", State: "blocked", Next: "retry_later", Reason: "active_work", Phase: "requested",
		SchemaValid: true, CommandValid: true, RootMatches: true, ControlPresent: true, ReportPresent: true, FromMatches: true, ReportValid: true,
	}
	if facts != want || strings.Contains(fmt.Sprint(facts), private) {
		t.Fatalf("blocked restart facts omitted public evidence or disclosed private data: %+v", facts)
	}
	response.SupervisorControl = nil
	facts = RestartFailure(rootID, original, response, nil)
	if facts.ControlPresent || facts.ReportPresent || facts.Action != "missing" || facts.Phase != "missing" {
		t.Fatalf("absent restart control was not nil-safe: %+v", facts)
	}
	response.SupervisorControl = &controlresponse.SupervisorControl{Action: "restart", State: "pending", NextAction: "repeat_same_restart"}
	facts = RestartFailure(rootID, original, response, nil)
	if !facts.ControlPresent || facts.ReportPresent || facts.Phase != "missing" || facts.FromMatches || facts.ReportValid {
		t.Fatalf("absent restart report was not nil-safe: %+v", facts)
	}
	response = controlresponse.Envelope{
		RootID: private, Command: private,
		SupervisorControl: &controlresponse.SupervisorControl{
			Action: private, State: private, NextAction: private, ReasonCode: private,
			RuntimeRestart: &runtimerestart.Response{FromStartup: private, Phase: infrarestart.RuntimeRestartPhase(private)},
		},
	}
	facts = RestartFailure(rootID, original, response, nil)
	want = RestartFacts{
		PublicCause: "ok", Action: "invalid", State: "invalid", Next: "invalid", Reason: "invalid", Phase: "invalid",
		ControlPresent: true, ReportPresent: true,
	}
	if facts != want || strings.Contains(fmt.Sprint(facts), private) {
		t.Fatalf("invalid restart facts lost identity refusal or disclosed private data: %+v", facts)
	}
}
