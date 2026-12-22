package outcome

import (
	"errors"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/commandline"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/selection"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Finish(a commandinput.Values, response controlresponse.Envelope, outcome infraupgrade.UpgradeOutcome, cause error) (controlresponse.Envelope, int, error) {
	control := response.SupervisorControl
	control.ClientFailures = supervisorfailure.UpgradeClientFailures(cause)
	control.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	control.NextAction = "stop_and_report"
	validationErr := outcome.Validate()
	if validationErr == nil {
		control.ReasonCode = outcome.ReasonCode
		cause = supervisorupgrade.FactCause(outcome.FailureFact, cause)
	}
	if validationErr == nil && outcome.Report != (infraupgrade.UpgradeReport{}) {
		report := outcome.Report
		control.Upgrade = &supervisorupgrade.Response{OperationID: string(report.OperationID), Mode: string(report.Mode), Phase: string(report.Phase), Completed: report.Completed, Abandoned: report.Abandoned}
		control.MigrationPhase = string(report.Phase)
	}
	if err := errors.Join(cause, validationErr); err != nil {
		result, code, resultErr := supervisorview.Cause(response, "supervisor upgrade could not be completed", err, 1)
		result.SupervisorControl.ReasonCode = supervisorUpgradeFailureReason(outcome.ReasonCode, validationErr, result.SupervisorControl.ReasonCode)
		return result, code, resultErr
	}
	if outcome == (infraupgrade.UpgradeOutcome{}) {
		return supervisorview.Cause(response, "supervisor upgrade returned no verified observation", task.ErrEvidenceFault, 1)
	}
	control.State = "blocked"
	switch outcome.Condition {
	case infraupgrade.UpgradePending, infraupgrade.UpgradeBusy:
		pendingAction(control, outcome.ReasonCode)
		return response, 3, nil
	case infraupgrade.UpgradeRefused:
		return supervisorview.Failure(response, "supervisor upgrade was refused", 1)
	case infraupgrade.UpgradeUnsupported:
		return supervisorview.Failure(response, "supervisor upgrade is unsupported", 1)
	case infraupgrade.UpgradeFault:
		return supervisorview.Failure(response, "supervisor upgrade failed", 1)
	case infraupgrade.UpgradeTimeout:
		result, code, resultErr := supervisorview.Failure(response, "supervisor upgrade timed out", 1)
		if outcome.ReasonCode == supervisormaintenance.MaintenanceDeadlineReason {
			// The owner verified that its maintenance observation ran out of
			// time before upgrade completion. Repeating the same request is
			// safe; closures it recorded can shorten the next scan.
			control.NextAction = "repeat_supervisor_ensure_owner"
		}
		return result, code, resultErr
	case infraupgrade.UpgradeOK:
	}
	return finishSuccessfulSupervisorUpgrade(a, response, outcome)
}

func pendingAction(control *controlresponse.SupervisorControl, reason string) {
	control.NextAction = "repeat_supervisor_ensure_owner"
	switch {
	case reason == "abandonment_pending":
		control.NextAction = "repeat_abandon_upgrade"
	case reason == "installation_upgrade_pending":
		control.NextAction = "inspect_installation_upgrade"
	case startreview.StartRequiresReview(reason):
		control.NextAction = "stop_and_report"
	case strings.HasPrefix(reason, "ordinary_migration_"):
		control.NextAction = "run_supervisor_migrate"
	}
}

func supervisorUpgradeFailureReason(ownerReason string, validationErr error, fallback string) string {
	if validationErr == nil && ownerReason != "" {
		return ownerReason
	}
	return fallback
}

func finishSuccessfulSupervisorUpgrade(a commandinput.Values, response controlresponse.Envelope, outcome infraupgrade.UpgradeOutcome) (controlresponse.Envelope, int, error) {
	control := response.SupervisorControl
	if outcome.Report == (infraupgrade.UpgradeReport{}) {
		if selection.RefreshOnly(a) {
			control.State = "helper_refreshed"
			control.NextAction = "inspect_supervisor_status"
			return response, 0, nil
		}
		if outcome.Disposition != (infradisposition.Disposition{}) {
			response.Status = "owner_ready"
			control.State = "ready"
			control.NextAction = "retry_dispatch"
			return response, 0, nil
		}
	}
	if outcome.Report.Abandoned {
		control.State = "upgrade_abandoned"
		control.NextAction = "inspect_supervisor_status"
		return response, 0, nil
	}
	if outcome.Report.Phase == infraupgrade.UpgradeAwaitingInstallation {
		control.State = "upgrade_prepared"
		control.NextAction = "install_then_complete_upgrade"
		control.Upgrade.CompletionCommand = commandline.CompletionCommand(a.Root, string(outcome.Report.OperationID))
		if !a.SupervisorPrepareUpgrade {
			return response, 3, nil
		}
		return response, 0, nil
	}
	if outcome.Report.Completed {
		control.State = "migrated"
		control.NextAction = "inspect_supervisor_status"
		if outcome.Disposition != (infradisposition.Disposition{}) {
			response.Status = "owner_ready"
			control.NextAction = "retry_dispatch"
		}
		return response, 0, nil
	}
	return supervisorview.Failure(response, "supervisor upgrade returned incomplete progress", 1)
}
