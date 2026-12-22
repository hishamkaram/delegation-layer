package upgradereplay

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This fast path is read-only and does not inspect an installed executable.
func Observe(ctx context.Context, pin taskdir.RootPin, operation infraupgrade.UpgradeOperationID) (upgradestate.PrivateUpgradeObservation, bool, error) {
	return Exact(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: operation})
}

// Exact filters wrong, closed and irreversible operations before any
// executable selection, helper refresh or serving release.
func Exact(ctx context.Context, pin taskdir.RootPin, request infraupgrade.UpgradeRequest) (upgradestate.PrivateUpgradeObservation, bool, error) {
	op, err := upgradestate.ParseUpgradeOperationID(string(request.OperationID))
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, true, err
	}
	observed, found, err := upgradeview.Observe(ctx, pin, op)
	if err != nil || !found {
		return observed, true, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if request.Action == infraupgrade.UpgradeAbandon {
		if observed.Completed || observed.Mode != upgradestate.UpgradeOperationRequired || (observed.Phase != upgradestate.UpgradeDraining && observed.Phase != upgradestate.UpgradeAbandoning) {
			return observed, true, upgradestate.ErrPrivateUpgradeOperation
		}
		// Even historical releases must acknowledge the fence removal under lock.
		return observed, false, nil
	}
	if observed.Abandoned || observed.Phase == upgradestate.UpgradeAbandoning {
		return upgradestate.PrivateUpgradeObservation{}, true, upgradestate.ErrPrivateUpgradeOperation
	}
	if observed.Completed {
		return observed, true, nil
	}
	return observed, false, nil
}
