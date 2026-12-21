package diagnostic_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	upgradediagnostic "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/diagnostic"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSupervisorUpgradeAcceptedTargetRefreshRequiresReview(t *testing.T) {
	binding := supervisorref.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}
	operation := "upgrade-v1:" + strings.Repeat("a", 32)
	outcome := infraupgrade.UpgradeOutcome{
		Condition:  infraupgrade.UpgradePending,
		ReasonCode: ownerrefresh.SuccessorStartAccepted,
		Preflight:  infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed},
		Report: infraupgrade.UpgradeReport{
			OperationID: infraupgrade.UpgradeOperationID(operation), Mode: infraupgrade.UpgradeOperationRequired,
			Phase: infraupgrade.UpgradeMigrating, Predecessor: binding,
		},
	}
	for _, arguments := range []commandinput.Values{{SupervisorOptions: commandinput.SupervisorOptions{SupervisorRefreshOwner: true}}, {SupervisorOptions: commandinput.SupervisorOptions{SupervisorCompleteUpgrade: operation}}, {SupervisorOptions: commandinput.SupervisorOptions{SupervisorCompleteUpgrade: operation, SupervisorRefreshOwner: true}}} {
		result := commandcapture.Of(upgradeoutcome.Finish(arguments, supervisorview.New("ensure-owner"), outcome, nil))
		control := result.Response.SupervisorControl
		if result.Err != nil || result.Code != 3 || control.NextAction != "stop_and_report" || control.ReasonCode != outcome.ReasonCode || control.Upgrade == nil || control.Upgrade.OperationID != operation || len(control.Upgrade.CompletionCommand) != 0 {
			t.Fatalf("accepted target proposed refresh/retry or lost exact operation: code=%d control=%+v err=%v", result.Code, control, result.Err)
		}
		diagnostic := supervisorview.New("status")
		diagnostic.SupervisorControl.MigrationReadiness = "ready"
		result.Code, result.Err = upgradediagnostic.ApplyDiagnostic(result.Response.SupervisorControl, result.Code, result.Err, diagnostic.SupervisorControl, nil)
		if result.Response.SupervisorControl.NextAction != "stop_and_report" || result.Response.SupervisorControl.Upgrade.OperationID != operation {
			t.Fatal("later queue diagnostic replaced accepted-target refusal with retry guidance")
		}
	}
}
