package clientfailure

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSupervisorUpgradeClientFailuresRedactsAndPreservesLegacyFailure(t *testing.T) {
	secret := errors.New("/private/socket pid=123 credential=secret")
	primary := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientReplyRead, true, errors.Join(context.Canceled, secret))
	cleanup := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientCleanup, true, secret)
	cause := errors.Join(primary, cleanup, primary)
	response := supervisorview.New("ensure-owner")
	got, code, causeErr := upgradeoutcome.Finish(commandinput.Values{}, response, infraupgrade.UpgradeOutcome{}, cause)
	if code != 1 || got.SupervisorControl.NextAction != "stop_and_report" || !errors.Is(causeErr, context.Canceled) || !errors.Is(causeErr, secret) {
		t.Fatalf("legacy failure semantics changed: %+v", got)
	}
	entries := got.SupervisorControl.ClientFailures
	if len(entries) != 2 || entries[0].Cause != "canceled" || entries[1].Cause != "operational" || !entries[0].OutcomeUnknown {
		t.Fatalf("lost independent diagnostics: %+v", entries)
	}
	requireRedactedClientFailures(t, got)
	legacy, _, legacyErr := upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), infraupgrade.UpgradeOutcome{}, context.Canceled)
	if !errors.Is(legacyErr, context.Canceled) || legacy.Error != got.Error || legacy.SupervisorControl.ReasonCode != got.SupervisorControl.ReasonCode {
		t.Fatal("diagnostics changed legacy reason or error")
	}
}

func requireRedactedClientFailures(t *testing.T, got controlresponse.Envelope) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"/private", "pid=123", "credential=secret"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("private error leaked: %s", encoded)
		}
	}
	if !strings.Contains(string(encoded), `"client_failures":[`) {
		t.Fatalf("missing additive array: %s", encoded)
	}
}

func TestSupervisorUpgradeVerifiedReplyKeepsOwnerReasonWithCleanup(t *testing.T) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeFault, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, ReasonCode: "owner_verified_reason"}
	outcome.Report = infraupgrade.UpgradeReport{OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeOperationRequired, Phase: infraupgrade.UpgradeMigrating, Predecessor: supervisorref.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}}
	cleanup := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientCleanup, false, errors.New("/private/close"))
	got, code, causeErr := upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, cleanup)
	if causeErr == nil || got.SupervisorControl.ReasonCode != "owner_verified_reason" || code != 1 || got.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("lost verified owner facts: %+v", got.SupervisorControl)
	}
	if got.SupervisorControl.Upgrade == nil || got.SupervisorControl.Upgrade.OperationID != string(outcome.Report.OperationID) {
		t.Fatal("validated OP lost after cleanup fault")
	}
	if entries := got.SupervisorControl.ClientFailures; len(entries) != 1 || entries[0].OutcomeUnknown {
		t.Fatalf("cleanup fabricated uncertainty: %+v", entries)
	}
}

func TestSupervisorUpgradeClientFailuresAbsentWithoutLocalFailure(t *testing.T) {
	response := supervisorview.New("status")
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "client_failures") || supervisorfailure.UpgradeClientFailures(nil) != nil {
		t.Fatal("non-upgrade response gained client diagnostics")
	}
}

func TestSupervisorUpgradeOwnerRefusalDoesNotInventClientFailure(t *testing.T) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeRefused, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, ReasonCode: "owner_refused"}
	got, code, causeErr := upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil)
	if causeErr == nil || code != 1 || got.SupervisorControl.ReasonCode != "owner_refused" || len(got.SupervisorControl.ClientFailures) != 0 {
		t.Fatalf("owner refusal became local error: %+v", got.SupervisorControl)
	}
}

func TestSupervisorUpgradePrecontactAndCleanupRemainIndependent(t *testing.T) {
	result, _, causeErr := supervisorview.Cause(supervisorview.New("ensure-owner"), "preparation failed", context.Canceled, 1)
	AttachPrecontact(result.SupervisorControl, causeErr)
	cleanup := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientCleanup, false, errors.New("private cleanup"))
	appendFailures(result.SupervisorControl, cleanup)
	entries := result.SupervisorControl.ClientFailures
	if len(entries) != 2 || entries[0].Step != "records" || entries[0].Cause != "canceled" || entries[1].Step != "cleanup" || entries[1].Cause != "operational" {
		t.Fatalf("cleanup hid original preparation failure: %+v", entries)
	}
}
