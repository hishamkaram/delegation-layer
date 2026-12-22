package upgradejournal

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func OpenStore(ctx context.Context, root string, registry predicate.Registry, plain bool) (*taskdir.Store, bool, error) {
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, registry)
	if supervisorroot.Absent(root, err) && plain {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !plain {
		return store, false, nil
	}
	fresh, err := BootstrapAbsent(root)
	if err != nil || fresh {
		return nil, fresh, errors.Join(infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientRecords, false, err), infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientCleanup, false, store.Close()))
	}
	return store, false, nil
}

func Active(ctx context.Context, store *taskdir.Store) (upgradestate.PrivateUpgradeObservation, bool, error) {
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, false, err
	}
	return upgradeview.Observe(ctx, pin, "")
}

func BootstrapAbsent(root string) (bool, error) {
	eligible, err := pueue.PrivateSupervisorInitialBootstrapEligible(root)
	if err != nil || eligible {
		return eligible, err
	}
	_, found, err := bindingrecord.Read(root)
	if err != nil || found {
		return false, err
	}
	return false, pueue.ErrPrivateSupervisorTransitionIncomplete
}

func Completion(ctx context.Context, store *taskdir.Store, operation infraupgrade.UpgradeOperationID) (infraupgrade.UpgradeOutcome, bool, error) {
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return infraupgrade.UpgradeOutcome{}, true, err
	}
	op, err := upgradestate.ParseUpgradeOperationID(string(operation))
	if err != nil {
		return infraupgrade.UpgradeOutcome{}, true, err
	}
	observed, found, err := upgradeview.Observe(ctx, pin, op)
	if err != nil || !found {
		return infraupgrade.UpgradeOutcome{}, true, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if observed.Abandoned || observed.Phase == upgradestate.UpgradeAbandoning {
		return infraupgrade.UpgradeOutcome{}, true, upgradestate.ErrPrivateUpgradeOperation
	}
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{OperationID: operation, Mode: infraupgrade.UpgradeMode(observed.Mode), Phase: infraupgrade.UpgradePhase(observed.Phase), Predecessor: observed.Predecessor, Completed: observed.Completed}}
	return outcome, observed.Completed, outcome.Validate()
}
