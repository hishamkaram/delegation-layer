package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestSupervisorUpgradeClientFailuresRedactsAndPreservesLegacyFailure(t *testing.T) {
	secret := errors.New("/private/socket pid=123 credential=secret")
	primary := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientMutation, infrastructure.UpgradeClientReplyRead, true, errors.Join(context.Canceled, secret))
	cleanup := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientMutation, infrastructure.UpgradeClientCleanup, true, secret)
	cause := errors.Join(primary, cleanup, primary)
	response := newSupervisorCommandResponse("ensure-owner")
	got := finishSupervisorUpgrade(Arguments{}, response, infrastructure.UpgradeOutcome{}, cause)
	if got.code != 1 || got.response.SupervisorControl.NextAction != "stop_and_report" || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, secret) {
		t.Fatalf("legacy failure semantics changed: %+v", got)
	}
	entries := got.response.SupervisorControl.ClientFailures
	if len(entries) != 2 || entries[0].Cause != "canceled" || entries[1].Cause != "operational" || !entries[0].OutcomeUnknown {
		t.Fatalf("lost independent diagnostics: %+v", entries)
	}
	encoded, err := json.Marshal(got.response)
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
	legacy := finishSupervisorUpgrade(Arguments{}, newSupervisorCommandResponse("ensure-owner"), infrastructure.UpgradeOutcome{}, context.Canceled)
	if legacy.response.Error != got.response.Error || legacy.response.SupervisorControl.ReasonCode != got.response.SupervisorControl.ReasonCode {
		t.Fatal("diagnostics changed legacy reason or error")
	}
}

func TestSupervisorUpgradeVerifiedReplyKeepsOwnerReasonWithCleanup(t *testing.T) {
	outcome := infrastructure.UpgradeOutcome{Condition: infrastructure.UpgradeFault, Preflight: infrastructure.UpgradePreflight{State: infrastructure.UpgradePreflightPassed}, ReasonCode: "owner_verified_reason"}
	outcome.Report = infrastructure.UpgradeReport{OperationID: infrastructure.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infrastructure.UpgradeOperationRequired, Phase: infrastructure.UpgradeMigrating, Predecessor: task.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: task.ExecutableIdentityInstalledPathV1}}
	cleanup := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientMutation, infrastructure.UpgradeClientCleanup, false, errors.New("/private/close"))
	got := finishSupervisorUpgrade(Arguments{}, newSupervisorCommandResponse("ensure-owner"), outcome, cleanup)
	if got.response.SupervisorControl.ReasonCode != "owner_verified_reason" || got.code != 1 || got.response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("lost verified owner facts: %+v", got.response.SupervisorControl)
	}
	if got.response.SupervisorControl.Upgrade == nil || got.response.SupervisorControl.Upgrade.OperationID != string(outcome.Report.OperationID) {
		t.Fatal("validated OP lost after cleanup fault")
	}
	if entries := got.response.SupervisorControl.ClientFailures; len(entries) != 1 || entries[0].OutcomeUnknown {
		t.Fatalf("cleanup fabricated uncertainty: %+v", entries)
	}
}

func TestSupervisorUpgradeClientFailuresAbsentWithoutLocalFailure(t *testing.T) {
	response := newSupervisorCommandResponse("status")
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "client_failures") || supervisorUpgradeClientFailures(nil) != nil {
		t.Fatal("non-upgrade response gained client diagnostics")
	}
}

func TestSupervisorUpgradePrecontactFailureIsLocal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := supervisorEnsureOwnerContext(ctx, Arguments{}, Dependencies{}, "")
	entries := got.response.SupervisorControl.ClientFailures
	if got.code != 1 || len(entries) != 1 || entries[0].Phase != "prepare" || entries[0].Step != "records" || entries[0].OutcomeUnknown {
		t.Fatalf("precontact failure not identified: %+v", entries)
	}
}

func TestSupervisorUpgradeOwnerRefusalDoesNotInventClientFailure(t *testing.T) {
	outcome := infrastructure.UpgradeOutcome{Condition: infrastructure.UpgradeRefused, Preflight: infrastructure.UpgradePreflight{State: infrastructure.UpgradePreflightPassed}, ReasonCode: "owner_refused"}
	got := finishSupervisorUpgrade(Arguments{}, newSupervisorCommandResponse("ensure-owner"), outcome, nil)
	if got.code != 1 || got.response.SupervisorControl.ReasonCode != "owner_refused" || len(got.response.SupervisorControl.ClientFailures) != 0 {
		t.Fatalf("owner refusal became local error: %+v", got.response.SupervisorControl)
	}
}

func TestSupervisorUpgradePrecontactAndCleanupRemainIndependent(t *testing.T) {
	result := failedSupervisorCause(newSupervisorCommandResponse("ensure-owner"), "preparation failed", context.Canceled, 1)
	attachSupervisorUpgradePrecontactFailure(&result)
	cleanup := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientCleanup, false, errors.New("private cleanup"))
	appendSupervisorUpgradeClientFailures(result.response.SupervisorControl, cleanup)
	entries := result.response.SupervisorControl.ClientFailures
	if len(entries) != 2 || entries[0].Step != "records" || entries[0].Cause != "canceled" || entries[1].Step != "cleanup" || entries[1].Cause != "operational" {
		t.Fatalf("cleanup hid original preparation failure: %+v", entries)
	}
}

func TestSupervisorUpgradeMissingExactCompletionHasLocalDiagnostic(t *testing.T) {
	store := newBareInspectionStore(t)
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	operation := "upgrade-v1:" + strings.Repeat("d", 32)
	got := supervisorEnsureOpened(t.Context(), Arguments{SupervisorCompleteUpgrade: operation}, Dependencies{}, store)
	entries := got.response.SupervisorControl.ClientFailures
	if got.code != 1 || !errors.Is(got.err, pueue.ErrPrivateUpgradeNotRetained) || got.response.SupervisorControl.NextAction != "stop_and_report" || got.response.SupervisorControl.Upgrade != nil {
		t.Fatalf("missing exact OP fabricated completion or lost Stop: %+v err=%v", got.response.SupervisorControl, got.err)
	}
	if len(entries) != 1 || entries[0].Phase != "prepare" || entries[0].Step != "records" || entries[0].Cause != "operational" || entries[0].OutcomeUnknown {
		t.Fatalf("missing exact OP lost local diagnostic: %+v", entries)
	}
	encoded, err := json.Marshal(got.response)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), store.Root) || strings.Contains(string(encoded), operation) {
		t.Fatalf("missing exact OP exposed private or unverified subject: %s", encoded)
	}
	assertMaintenanceStatusRootUnchanged(t, store.Root, before)
}
