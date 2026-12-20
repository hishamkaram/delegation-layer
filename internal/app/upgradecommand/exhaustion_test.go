package upgradecommand_test

import (
	"strings"
	"testing"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	maintenancecore "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	upgradediagnostic "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/diagnostic"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSupervisorUpgradeExhaustedStartCannotBecomeRetryGuidance(t *testing.T) {
	binding := supervisorref.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}
	for _, reason := range []string{"predecessor_birth_unknown", "predecessor_boot_changed", "predecessor_boot_unknown", "predecessor_wait_closed", "predecessor_not_ready", "predecessor_pid_mismatch", "predecessor_pair_missing", "successor_birth_unknown", "successor_boot_changed", "successor_wait_closed", "successor_pid_mismatch", "successor_not_ready"} {
		t.Run(reason, func(t *testing.T) {
			outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, ReasonCode: reason, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining, Predecessor: binding}}
			result, exitCode, resultErr := upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil)
			if resultErr != nil || exitCode != 3 || result.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatalf("exhausted start proposed repeat: %+v", result)
			}
			diagnostic := supervisorview.New("status")
			diagnostic.SupervisorControl.ObservedAt = "2026-11-20T18:00:00Z"
			diagnostic.SupervisorControl.MigrationReadiness = "blocked"
			diagnostic.SupervisorControl.FirstBlocker = &maintenancecore.MaintenanceBlocker{Kind: "task", ReasonCode: "runtime_closure_unproven", NextAction: "human_review_task"}
			exitCode, resultErr = upgradediagnostic.ApplyDiagnostic(result.SupervisorControl, exitCode, resultErr, diagnostic.SupervisorControl, nil)
			control := result.SupervisorControl
			if exitCode != 3 || resultErr != nil || control.ReasonCode != reason || control.NextAction != "stop_and_report" || control.FirstBlocker == nil {
				t.Fatalf("later diagnostic erased exhausted operation: %+v", control)
			}
		})
	}
}
