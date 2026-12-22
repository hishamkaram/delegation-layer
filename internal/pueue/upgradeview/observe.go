package upgradeview

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/abandonment"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observe(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID) (upgradestate.PrivateUpgradeObservation, bool, error) {
	if op != "" {
		if _, err := upgradestate.ParseUpgradeOperationID(string(op)); err != nil {
			return upgradestate.PrivateUpgradeObservation{}, false, err
		}
	}
	if err := controlpin.Check(ctx, root); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, false, err
	}
	observation, found, err := observePrivateUpgradeRecords(ctx, root, op)
	rootErr := controlpin.Check(ctx, root)
	if err != nil || rootErr != nil {
		return upgradestate.PrivateUpgradeObservation{}, false, errors.Join(err, rootErr)
	}
	return observation, found, nil
}

func observePrivateUpgradeRecords(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID) (upgradestate.PrivateUpgradeObservation, bool, error) {
	record, found, err := drainread.Read(root, op)
	if err == nil && found {
		return record.Observation(), true, ctx.Err()
	}
	// A current operation does not erase the immutable completed OP history.
	if err != nil && !prooferr.DecisionIs(err, upgradestate.ErrPrivateUpgradeOperation) {
		return upgradestate.PrivateUpgradeObservation{}, false, err
	}
	if op == "" {
		return upgradestate.PrivateUpgradeObservation{}, false, err
	}
	history, _, readErr := migrationhistory.Read(filepath.Join(root.Root(), privatepath.SupervisorDirectory))
	if readErr != nil {
		return upgradestate.PrivateUpgradeObservation{}, false, readErr
	}
	for _, completed := range history.Migrations {
		u := completed.UpgradeGeneration
		if u.OperationID == op && u.Root == drainread.Subject(root) && u.Completed {
			return upgradestate.PrivateUpgradeObservation{OperationID: op, Mode: u.Mode, Phase: upgradestate.UpgradeMigrating, Predecessor: u.Predecessor, Completed: true, Target: u.Target}, true, ctx.Err()
		}
	}
	released, retained, readErr := abandonment.Read(root, op)
	if readErr != nil {
		return upgradestate.PrivateUpgradeObservation{}, false, readErr
	}
	if retained {
		observation := released.Observation()
		observation.Abandoned = true
		return observation, true, ctx.Err()
	}
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, false, err
	}
	return upgradestate.PrivateUpgradeObservation{}, false, ctx.Err()
}
