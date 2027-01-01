package supervisortransition

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	maintenancecore "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"

	maintenancediagnostic "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/diagnostic"
	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	maintenanceprojection "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/projection"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorroot"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Migrate(ctx context.Context, store *taskdir.Store, response controlresponse.Envelope, lookup func() installation.ExecutableLookup, options pueue.Options, routing func() configuration.OwnerRouting) (controlresponse.Envelope, int, error) {
	response.RootID = store.RootID
	initialized, err := supervisorroot.MigrationInitialized(ctx, store)
	if err != nil {
		return supervisormigration.Failure(response, err)
	}
	if !initialized {
		return supervisorview.NotInitialized(response)
	}
	runtime := supervisorcontrol.ControlRuntime{Options: options, Lookup: lookup(), Routing: routing()}
	_, report, err := runtime.MigrateOwn(ctx, store)
	if startcontention.Only(err) {
		// Nothing was migrated, and a supervisor that is still starting has
		// nothing to diagnose.
		return supervisorview.Cause(response, "Delegate did not migrate the supervisor.", err, 1)
	}
	result, code, cause := supervisormigration.Project(response, report, err)
	if err != nil {
		diagnostic, _, diagnosticErr := maintenancediagnostic.Diagnostic(ctx, store, lookup, options)
		cause = FinishDiagnostic(result.SupervisorControl, cause, diagnostic.SupervisorControl, diagnosticErr, err)
	}
	return result, code, cause
}

func FinishDiagnostic(control *controlresponse.SupervisorControl, cause error, diagnostic *controlresponse.SupervisorControl, diagnosticErr, original error) error {
	maintenanceprojection.AttachDiagnostic(control, diagnostic)
	if diagnosticErr != nil {
		cause = supervisorfailure.Public("Supervisor migration and its later diagnostic could not be completed.", errors.Join(cause, diagnosticErr))
		control.NextAction = "stop_and_report"
	} else if maintenancecore.MaintenanceBusy(original) {
		maintenanceguidance.ApplyGuidance(control)
	}
	return cause
}
