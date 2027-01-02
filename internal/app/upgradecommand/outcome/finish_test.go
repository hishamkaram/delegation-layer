package outcome_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSupervisorUpgradeProjectionSeparatesHistoryFromReadiness(t *testing.T) {
	binding := supervisorref.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeOperationRequired, Phase: infraupgrade.UpgradeMigrating, Predecessor: binding, Completed: true}}
	result := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
	if result.Code != 0 || result.Response.Status == "owner_ready" || result.Response.SupervisorControl.NextAction != "inspect_supervisor_status" {
		t.Fatalf("historical completion became admission authority: %+v", result)
	}
	data, err := json.Marshal(result.Response.SupervisorControl)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "/private") || strings.Contains(string(data), "predecessor") {
		t.Fatalf("public control leaked internal binding: %s", data)
	}
	for _, cause := range []error{os.ErrPermission, errors.Join(upgradestate.ErrPrivateUpgradePending, os.ErrPermission), context.Canceled} {
		fault := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, cause))
		if fault.Code != 1 || fault.Response.SupervisorControl.Upgrade == nil || !fault.Response.SupervisorControl.Upgrade.Completed {
			t.Fatalf("fault lost committed progress: %+v", fault)
		}
	}
	assertAbandonment(t, outcome)
	outcome.Report = infraupgrade.UpgradeReport{}
	outcome.Condition = infraupgrade.UpgradePending
	outcome.ReasonCode = "ordinary_migration_accepted_pending"
	blocked := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
	if blocked.Code != 3 || blocked.Response.SupervisorControl.NextAction != "run_supervisor_migrate" || blocked.Response.SupervisorControl.Upgrade != nil {
		t.Fatalf("ordinary migration was adopted or looped: %+v", blocked)
	}
}

func assertAbandonment(t *testing.T, outcome infraupgrade.UpgradeOutcome) {
	t.Helper()
	outcome.Report.Phase = infraupgrade.UpgradeDraining
	outcome.Report.Completed = false
	outcome.Report.Abandoned = true
	released := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
	c := released.Response.SupervisorControl
	if released.Code != 0 || c.State != "upgrade_abandoned" || c.Upgrade == nil || !c.Upgrade.Abandoned || c.Upgrade.Completed || c.NextAction != "inspect_supervisor_status" || released.Response.Status == "owner_ready" {
		t.Fatalf("release confused with installation or readiness: %+v", released)
	}
}

type supervisorUpgradeAncillaryFailureCase struct {
	name          string
	reason        string
	cause         error
	invalidReport bool
	wantReason    string
	wantReport    bool
	wantError     string
}

func TestSupervisorUpgradeAncillaryFailurePreservesValidatedOwnerReason(t *testing.T) {
	const ownerReason = "predecessor_wait_pending"
	const publicFailure = "supervisor upgrade could not be completed"
	const observationFailure = publicFailure + ". Supervisor observation could not establish a safe recovery action."
	privateCause := errors.New("PRIVATE-OWNER-PROJECTION-CANARY /private/owner-observation")
	binding := supervisorref.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}
	operation := infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32))
	for _, fixture := range []supervisorUpgradeAncillaryFailureCase{
		{"cancelled", ownerReason, context.Canceled, false, ownerReason, true, observationFailure},
		{"deadline", ownerReason, context.DeadlineExceeded, false, ownerReason, true, observationFailure},
		{"opaque private fault", ownerReason, privateCause, false, ownerReason, true, publicFailure},
		{"empty reason fallback", "", context.Canceled, false, "observation_failed", true, observationFailure},
		{"invalid report", ownerReason, context.Canceled, true, "observation_failed", false, observationFailure},
		{"invalid reason", "/private/UNTRUSTED", context.Canceled, false, "observation_failed", false, observationFailure},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			assertSupervisorUpgradeAncillaryFailure(t, fixture, binding, operation)
		})
	}
}

func assertSupervisorUpgradeAncillaryFailure(t *testing.T, fixture supervisorUpgradeAncillaryFailureCase, binding supervisorref.SupervisorRef, operation infraupgrade.UpgradeOperationID) {
	t.Helper()
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, ReasonCode: fixture.reason, Report: infraupgrade.UpgradeReport{OperationID: operation, Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeAuthorized, Predecessor: binding}}
	if fixture.invalidReport {
		outcome.Report.OperationID = "invalid-operation"
	}
	if valid := outcome.Validate() == nil; valid != fixture.wantReport {
		t.Fatalf("fixture validation=%t want %t", valid, fixture.wantReport)
	}
	result := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, fixture.cause))
	control := result.Response.SupervisorControl
	got := struct {
		code                               int
		state, reason, next, status, error string
	}{result.Code, control.State, control.ReasonCode, control.NextAction, result.Response.Status, result.Err.Error()}
	want := struct {
		code                               int
		state, reason, next, status, error string
	}{1, "unavailable", fixture.wantReason, "stop_and_report", "", fixture.wantError}
	if got != want {
		t.Errorf("failure projection=%+v want %+v", got, want)
	}
	var wantReport *supervisorupgrade.Response
	if fixture.wantReport {
		wantReport = &supervisorupgrade.Response{OperationID: string(operation), Mode: "reactive", Phase: "authorized"}
	}
	if !reflect.DeepEqual(control.Upgrade, wantReport) {
		t.Errorf("upgrade report=%+v want %+v", control.Upgrade, wantReport)
	}
	if !errors.Is(result.Err, fixture.cause) {
		t.Fatal("public error lost the ancillary cause")
	}
	var output strings.Builder
	if err := responsejson.WriteResponse(&output, "supervisor", &result.Response, result.Err); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "PRIVATE-OWNER-PROJECTION-CANARY") || strings.Contains(output.String(), "/private/") {
		t.Fatalf("private failure escaped public output: %s", output.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal([]byte(output.String()), &response); err != nil {
		t.Fatal(err)
	}
	if response.SupervisorControl.ReasonCode != fixture.wantReason || response.Error != fixture.wantError {
		t.Fatalf("serialized failure changed reason or message: %s", output.String())
	}
}

func TestSupervisorUpgradePrepareProjectionKeepsExactOperation(t *testing.T) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeOperationRequired, Phase: infraupgrade.UpgradeAwaitingInstallation, Predecessor: supervisorref.SupervisorRef{ClientExecutable: "/pueue", DaemonExecutable: "/pueued", ConfigPath: "/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}}}
	a := commandinput.Values{SupervisorOptions: commandinput.SupervisorOptions{SupervisorPrepareUpgrade: true}, Root: "/state"}
	prepared := commandcapture.Of(upgradeoutcome.Finish(a, supervisorview.New("ensure-owner"), outcome, nil))
	want := []string{"delegate", "--root", "/state", "supervisor", "ensure-owner", "--complete-upgrade", string(outcome.Report.OperationID), "--refresh-owner", "--json"}
	if prepared.Code != 0 || !reflect.DeepEqual(prepared.Response.SupervisorControl.Upgrade.CompletionCommand, want) {
		t.Fatalf("preparation result=%+v", prepared)
	}
	a.SupervisorPrepareUpgrade = false
	plain := commandcapture.Of(upgradeoutcome.Finish(a, supervisorview.New("ensure-owner"), outcome, nil))
	if plain.Code != 3 || plain.Response.SupervisorControl.Upgrade.OperationID != string(outcome.Report.OperationID) {
		t.Fatal("plain ensure authorized proactive completion")
	}
}

func TestSupervisorUpgradeFailureDiagnosticsPreserveTypedCondition(t *testing.T) {
	for _, fixture := range []struct {
		condition infraupgrade.UpgradeCondition
		message   string
	}{
		{infraupgrade.UpgradeRefused, "supervisor upgrade was refused"},
		{infraupgrade.UpgradeUnsupported, "supervisor upgrade is unsupported"},
		{infraupgrade.UpgradeFault, "supervisor upgrade failed"},
		{infraupgrade.UpgradeTimeout, "supervisor upgrade timed out"},
	} {
		t.Run(string(fixture.condition), func(t *testing.T) {
			outcome := infraupgrade.UpgradeOutcome{Condition: fixture.condition, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}
			result := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
			if result.Code != 1 || result.Response.Error != fixture.message || result.Err == nil || result.Err.Error() != fixture.message {
				t.Fatalf("typed failure was misreported: code=%d error=%q cause=%v", result.Code, result.Response.Error, result.Err)
			}
			if result.Response.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatal("failed upgrade advised continued mutation")
			}
		})
	}
}

// Only a request that never reached an owner may be repeated.
func TestSupervisorUpgradeAdvisesRetryOnlyForAStartInProgress(t *testing.T) {
	starting := startcontention.InProgress(task.ErrLockBusy)
	cases := map[string]struct {
		cause error
		next  string
	}{
		"start in progress": {infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientEstablishment, false, starting), "retry_later"},
		"failed cleanup":    {errors.Join(infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientEstablishment, false, starting), infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientCleanup, false, os.ErrPermission)), "stop_and_report"},
		"unknown mutation":  {infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientReplyRead, true, task.ErrLockBusy), "stop_and_report"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			result := commandcapture.Of(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), infraupgrade.UpgradeOutcome{}, test.cause))
			control := result.Response.SupervisorControl
			if result.Code != 1 || control.NextAction != test.next || (control.ReasonCode == "supervisor_start_in_progress") != (test.next == "retry_later") {
				t.Fatalf("code %d control %+v", result.Code, control)
			}
		})
	}
}
