package retained

import (
	"context"
	"errors"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Attach(ctx context.Context, store *taskdir.Store, expected upgradestate.PrivateUpgradeObservation, control *controlresponse.SupervisorControl, code int, resultErr error) (int, error) {
	if control.Upgrade == nil {
		return code, resultErr
	}
	diagnosticContext, cancel := context.WithTimeout(ctx, pueue.DefaultObservationTimeout)
	defer cancel()
	facts := upgradediagnostic.Diagnostic{
		Migration: "unknown", Target: "unknown", SelectedPair: "unknown",
		PredecessorStart: "unknown", SuccessorStart: "unknown", Fault: "root_unverified",
	}
	pin, err := store.PinRootContext(diagnosticContext)
	if err == nil {
		facts, err = pueue.ReadPrivateUpgradeDiagnostic(diagnosticContext, pin, expected)
	}
	control.Upgrade.Diagnostic = &supervisorupgrade.Diagnostic{Diagnostic: facts, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err != nil {
		code = 1
		resultErr = supervisorfailure.Public("retained supervisor upgrade diagnostic could not be completed", errors.Join(resultErr, err))
		// Only a diagnostic stopped purely by the caller's own expired
		// observation keeps guidance that was itself chosen for a maintenance
		// deadline; its facts stay unknown. Any other failure is a fault.
		_, interrupted := maintenance.MaintenanceInterruption(err)
		if ctx.Err() == nil || !interrupted || control.ReasonCode != maintenance.MaintenanceDeadlineReason {
			control.NextAction = "stop_and_report"
		}
	}
	return code, resultErr
}
