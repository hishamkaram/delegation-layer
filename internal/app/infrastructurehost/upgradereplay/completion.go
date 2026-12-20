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
	op, err := upgradestate.ParseUpgradeOperationID(string(operation))
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, true, err
	}
	observed, found, err := upgradeview.Observe(ctx, pin, op)
	if err != nil || !found {
		return observed, true, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if observed.Completed {
		return observed, true, nil
	}
	return observed, false, nil
}
