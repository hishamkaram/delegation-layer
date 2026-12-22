package upgradecommand

import (
	"context"

	upgradediagnostic "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/diagnostic"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	maintenancecore "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	maintenancediagnostic "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Runtime obtains routing only after completion recovery rules out a retained answer.
type Runtime struct {
	Options func() pueue.Options
	Lookup  func() installation.ExecutableLookup
	Routing func() configuration.OwnerRouting
}

func (runtime Runtime) Ensure(ctx context.Context, a commandinput.Values, store *taskdir.Store, request infraupgrade.UpgradeRequest, refresh bool) (controlresponse.Envelope, int, error) {
	response := supervisorview.New("ensure-owner")
	response.RootID = store.RootID
	options := runtime.Options()
	if request.Action == infraupgrade.UpgradeComplete {
		observed, done, observeErr := upgradejournal.Completion(ctx, store, request.OperationID)
		if done || observeErr != nil {
			return upgradeoutcome.Finish(a, response, observed, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientRecords, false, observeErr))
		}
	}
	control := supervisorcontrol.ControlRuntime{Options: options, Lookup: runtime.Lookup(), Routing: runtime.Routing()}
	outcome, err := control.UpgradeOwn(ctx, store, request, refresh)
	result, code, cause := upgradeoutcome.Finish(a, response, outcome, err)
	// A verified maintenance-observation deadline already reports its cause; a
	// later full diagnostic scan would repeat that observation without its time.
	maintenanceDeadline := outcome.Condition == infraupgrade.UpgradeTimeout && outcome.ReasonCode == maintenancecore.MaintenanceDeadlineReason
	if outcome.Report.Phase == infraupgrade.UpgradeDraining && !maintenanceDeadline && !request.Action.Coordination() {
		diagnostic, _, diagnosticErr := maintenancediagnostic.Diagnostic(ctx, store, runtime.Lookup, options)
		code, cause = upgradediagnostic.ApplyDiagnostic(result.SupervisorControl, code, cause, diagnostic.SupervisorControl, diagnosticErr)
	}
	return result, code, cause
}
