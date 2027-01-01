package supervisormigration

import (
	"errors"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	upgradestartreview "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"

	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	maintenanceprojection "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/projection"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

func finishSupervisorMigration(response controlresponse.Envelope, state supervisorMigrationState, err error) (controlresponse.Envelope, int, error) {
	if err != nil {
		return Failure(response, err)
	}
	response.SupervisorControl.State = "migrated"
	if state.externalInspectionGroup {
		response.SupervisorControl.LegacyReachability = "not_managed"
		response.SupervisorControl.ActiveWork = "unknown"
	} else if state.noInspectionGroup {
		response.SupervisorControl.LegacyReachability = "not_present"
		response.SupervisorControl.ActiveWork = state.activeWork
	} else {
		response.SupervisorControl.LegacyReachability = "recovered"
		response.SupervisorControl.ActiveWork = "none"
	}
	response.SupervisorControl.MigrationPhase = "complete"
	response.SupervisorControl.NextAction = "retry_dispatch"
	return response, 0, nil
}

func Failure(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	control := response.SupervisorControl
	control.ReasonCode = supervisorfailure.ReasonCode(err)
	var upgradeFailure *upgradestate.PrivateUpgradeError
	if errors.As(err, &upgradeFailure) && upgradeFailure != nil && upgradestartreview.StartRequiresReview(upgradeFailure.ReasonCode) {
		control.ReasonCode = upgradeFailure.ReasonCode
	}
	control.MigrationReadiness = "unknown"
	control.ActiveWork = "unknown"
	var diagnostic *supervisormaintenance.MaintenanceError
	if errors.As(err, &diagnostic) {
		maintenanceprojection.ApplyAssessment(control, diagnostic.Assessment)
		control.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if supervisormaintenance.MaintenanceBusy(err) && diagnostic != nil {
		control.State = "blocked"
		control.NextAction = "wait_for_legacy_work"
		maintenanceguidance.ApplyGuidance(control)
		return response, 1, supervisorfailure.Public("Supervisor maintenance is blocked.", err)
	}
	control.State = "unavailable"
	control.MigrationReadiness = "unknown"
	control.FirstBlocker = &supervisormaintenance.MaintenanceBlocker{Kind: "evidence", ReasonCode: "maintenance_evidence_fault", NextAction: "stop_and_report"}
	if entryrefusal.Of(err) != nil {
		control.FirstBlocker = supervisormaintenance.RuntimeMaintenanceBlocker(err, false)
	}
	if upgradestartreview.StartRequiresReview(control.ReasonCode) {
		control.FirstBlocker.Kind = "upgrade"
		control.FirstBlocker.ReasonCode = control.ReasonCode
	}
	control.NextAction = "stop_and_report"
	return response, 1, supervisorfailure.Public("Delegate could not safely migrate the legacy supervisor.", err)
}

func manualSupervisorMigrationResult(state supervisorMigrationState, err error) (controlresponse.Envelope, int, error) {
	response := supervisorview.New("migrate")
	if err == nil && state.notInitialized {
		return supervisorview.NotInitialized(response)
	}
	return finishSupervisorMigration(response, state, err)
}

// Public projection owns migration report policy. Check the closed transport
// representation independently rather than deriving a second set of rules.
func Report(result controlresponse.Envelope) (infrapreparation.ManualMigrationReport, error) {
	control := result.SupervisorControl
	if control == nil {
		return infrapreparation.ManualMigrationReport{}, infraorigin.ErrIdentity
	}
	report := infrapreparation.ManualMigrationReport{
		State:  infrapreparation.ManualMigrationState(control.State),
		Legacy: infrapreparation.ManualMigrationLegacy(control.LegacyReachability),
		Active: infrapreparation.ManualMigrationActive(control.ActiveWork),
	}
	// Protocol 4 cannot represent a closure-only blocker. Preserve its frozen
	// shapes without reporting positive queue activity that was never observed.
	if report.State == infrapreparation.ManualMigrationBlocked && report.Active != infrapreparation.ManualMigrationActivePresent {
		report.State = infrapreparation.ManualMigrationUnavailable
		report.Active = infrapreparation.ManualMigrationActiveUnknown
	}
	if err := report.Validate(); err != nil {
		return infrapreparation.ManualMigrationReport{}, err
	}
	return report, nil
}

// A completed report remains an observed fact even when later cleanup failed.
// Error policy still controls the exit code and whether another command is safe.
func Project(response controlresponse.Envelope, report infrapreparation.ManualMigrationReport, cause error) (controlresponse.Envelope, int, error) {
	if report == (infrapreparation.ManualMigrationReport{}) {
		return Failure(response, errors.Join(cause, infraprotocol.ErrOwnerRequest))
	}
	if err := report.Validate(); err != nil {
		return Failure(response, errors.Join(cause, err))
	}
	if cause == nil {
		if err := report.ValidateCondition(infradisposition.PreparationOK); err != nil {
			return Failure(response, err)
		}
		if report.State == infrapreparation.ManualMigrationNotInitialized {
			return supervisorview.NotInitialized(response)
		}
	}
	result, code, resultErr := response, 0, error(nil)
	if cause != nil {
		result, code, resultErr = Failure(response, cause)
	} else {
		result.SupervisorControl.NextAction = "retry_dispatch"
	}
	control := result.SupervisorControl
	control.State = string(report.State)
	control.LegacyReachability = string(report.Legacy)
	control.ActiveWork = string(report.Active)
	if report.State == infrapreparation.ManualMigrationMigrated {
		control.MigrationPhase = "complete"
	}
	return result, code, resultErr
}
