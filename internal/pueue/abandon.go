package pueue

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/abandonment"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainproof"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// AbandonPrivateUpgradeWithLock releases only the exact reversible preparation.
// It never authorizes installation, launches a predecessor or stops a daemon.
func AbandonPrivateUpgradeWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	if op == "" {
		return upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation
	}
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	observed, found, err := upgradeview.Observe(ctx, root, op)
	if err != nil || !found {
		return upgradestate.PrivateUpgradeObservation{}, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if observed.Abandoned {
		return drainproof.Acknowledge(root, observed)
	}
	drain, found, err := drainread.Read(root, op)
	if err != nil || !found {
		return upgradestate.PrivateUpgradeObservation{}, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if err = drain.RequireOwner(options.CoordinatedUpgrade); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	next, err := checkedAbandonment(root, drain, options)
	if err != nil {
		return observed, err
	}
	if drain.Phase == upgradestate.UpgradeDraining && (next.RetiringAlias || drain.PredecessorStart.Accepted()) {
		if err = checkAbandonmentPredecessor(ctx, root, next, options); err != nil {
			return observed, err
		}
	}
	err = guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error {
		if commitErr := commitAbandonment(ctx, root, drain, next, options); commitErr != nil {
			return commitErr
		}
		observed = next.Observation()
		observed.Abandoned = true
		return nil
	})
	return observed, err
}

func checkedAbandonment(root taskdir.RootPin, drain drainrecord.Record, options Options) (drainrecord.Record, error) {
	next, err := abandonment.Candidate(root, drain)
	if err != nil {
		return drainrecord.Record{}, err
	}
	if err = requirePrivateUpgradeColdPair(drain); err != nil {
		return drainrecord.Record{}, err
	}
	// The primary must work on its own after the recovery alias is gone.
	if err = validatePrivateUpgradeReselectionConfig(root.Root(), drain.Predecessor, false, options); err != nil {
		return drainrecord.Record{}, err
	}
	return next, nil
}

func checkAbandonmentPredecessor(ctx context.Context, root taskdir.RootPin, next drainrecord.Record, options Options) error {
	client, err := preparePrivateUpgradePredecessor(ctx, root, next, options)
	if err != nil {
		return err
	}
	if next.PredecessorStart.Accepted() {
		err = client.verifyPrivateUpgradePredecessor(ctx, root, next.PredecessorStart)
	}
	if err == nil && next.RetiringAlias {
		err = client.authorizePrivateMigrationQueue(ctx, root.Root(), client)
	}
	return errors.Join(err, client.CloseAfterPending(err))
}

func commitAbandonment(ctx context.Context, root taskdir.RootPin, drain, next drainrecord.Record, options Options) error {
	if authErr := requirePrivateUpgradeAuthority(ctx, root, options); authErr != nil {
		return authErr
	}
	verified, checkErr := checkedAbandonment(root, drain, options)
	if checkErr != nil || verified != next {
		return prooferr.Classify(protocol.ErrBinding, checkErr)
	}
	if drain != next {
		if writeErr := writePrivateUpgradeReplacement(root, next); writeErr != nil {
			return writeErr
		}
	}
	// The immutable receipt must survive before retiring either alias
	// file. No caller may report release until the fence is durably gone.
	if saveErr := abandonment.Retain(root, next); saveErr != nil {
		return saveErr
	}
	if next.RetiringAlias {
		if clearErr := clearPrivateRecoveryBindingAuthorized(root.Root(), &next.Predecessor, true); clearErr != nil {
			return clearErr
		}
	}
	if clearErr := clearPrivateUpgradeWithinCommit(ctx, root, next); clearErr != nil {
		return clearErr
	}
	return nil
}
