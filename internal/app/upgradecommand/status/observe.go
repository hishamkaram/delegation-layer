package status

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/status/retained"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	maintenancediagnostic "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/diagnostic"
	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	maintenanceprojection "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/projection"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Status(ctx context.Context, store *taskdir.Store, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope, observed upgradestate.PrivateUpgradeObservation) (result controlresponse.Envelope, code int, resultErr error) {
	control := response.SupervisorControl
	control.State = "blocked"
	control.MigrationPhase = string(observed.Phase)
	control.Upgrade = &supervisorupgrade.Response{OperationID: string(observed.OperationID), Mode: string(observed.Mode), Phase: string(observed.Phase)}
	control.NextAction = "run_supervisor_ensure_owner"
	defer func() {
		code, resultErr = retained.Attach(ctx, store, observed, result.SupervisorControl, code, resultErr)
	}()
	control.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if observed.Coordinated {
		control.NextAction = "inspect_installation_upgrade"
		return response, 0, nil
	}
	if observed.Phase == upgradestate.UpgradeAbandoning {
		control.NextAction = "repeat_abandon_upgrade"
		return response, 0, nil
	}
	if observed.Phase == upgradestate.UpgradeAwaitingInstallation {
		control.NextAction = "install_then_complete_upgrade"
	}
	if observed.Phase != upgradestate.UpgradeDraining {
		return response, 0, nil
	}
	diagnostic, _, diagnosticErr := maintenancediagnostic.Diagnostic(ctx, store, lookup, options)
	maintenanceprojection.AttachDiagnostic(control, diagnostic.SupervisorControl)
	if diagnosticErr != nil {
		observation, exit, statusErr := supervisorview.Maintenance(response, "supervisor maintenance observation failed", diagnosticErr)
		control.NextAction = "stop_and_report"
		if reason, interrupted := maintenance.MaintenanceObservationInterrupted(diagnosticErr); interrupted && reason == maintenance.MaintenanceDeadlineReason {
			// This passive observation ran out of time. The retained
			// operation's own owner proves and records closure incrementally.
			control.NextAction = "run_supervisor_ensure_owner"
		}
		return observation, exit, statusErr
	}
	maintenanceguidance.ApplyGuidance(control)
	return response, 0, nil
}
