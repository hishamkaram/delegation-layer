package pueue

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainproof"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func BeginPrivateUpgradeWithLock(ctx context.Context, root taskdir.RootPin, mode upgradestate.UpgradeMode, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	return beginPrivateUpgrade(ctx, root, mode, "", options)
}

// BeginCoordinatedUpgradeWithLock binds an already journaled coordinator ID.
// A retry may join only the original, still reversible preparation.
func BeginCoordinatedUpgradeWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	if _, err := upgradestate.ParseUpgradeOperationID(string(op)); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	return beginPrivateUpgrade(ctx, root, upgradestate.UpgradeOperationRequired, op, options)
}

func beginPrivateUpgrade(ctx context.Context, root taskdir.RootPin, mode upgradestate.UpgradeMode, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if mode != upgradestate.UpgradeReactive && mode != upgradestate.UpgradeOperationRequired {
		return upgradestate.PrivateUpgradeObservation{}, protocol.ErrBinding
	}
	if options.CoordinatedUpgrade != op {
		return upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation
	}
	if record, found, err := drainread.Read(root, op); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	} else if found {
		return replayPrivateUpgradeBegin(ctx, root, record, options)
	}
	facts, err := generationfacts.Load(root.Root())
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if !facts.PublishedFound {
		return upgradestate.PrivateUpgradeObservation{}, ErrPrivateSupervisorNotInitialized
	}
	complete, err := facts.Complete(facts.Published, false)
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if !complete {
		return upgradestate.PrivateUpgradeObservation{}, ErrPrivateSupervisorTransitionIncomplete
	}
	if op == "" {
		id, idErr := randomid.NewRandomID()
		if idErr != nil {
			return upgradestate.PrivateUpgradeObservation{}, idErr
		}
		op = upgradestate.UpgradeOperationID("upgrade-v1:" + id)
	}
	candidate := drainrecord.Record{Root: drainread.Subject(root), Predecessor: facts.Published, OperationID: op, Mode: mode, Phase: upgradestate.UpgradeDraining, Coordinated: options.CoordinatedUpgrade != ""}
	accepted, err := commitPrivateUpgradeBegin(ctx, root, candidate, options)
	if accepted.OperationID == "" {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	return accepted.Observation(), err
}

func replayPrivateUpgradeBegin(ctx context.Context, root taskdir.RootPin, record drainrecord.Record, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	if err := record.RequireOwner(options.CoordinatedUpgrade); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if record.Phase == upgradestate.UpgradeAbandoning {
		return record.Observation(), upgradestate.Pending("abandonment_pending", nil)
	}
	if record.Coordinated && record.Phase != upgradestate.UpgradeDraining {
		return upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation
	}
	// A retried begin reports this fence as accepted, so a drain whose
	// publication never reached its barrier is acknowledged first.
	if err := recordfile.Acknowledge(filepath.Join(root.Root(), privatepath.SupervisorDirectory)); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	err := guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error { return controlpin.Check(ctx, root) })
	return record.Observation(), err
}

func commitPrivateUpgradeBegin(ctx context.Context, root taskdir.RootPin, candidate drainrecord.Record, options Options) (drainrecord.Record, error) {
	var accepted drainrecord.Record
	err := guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error {
		var acceptErr error
		accepted, acceptErr = acceptPrivateUpgradeWithinCommit(ctx, root, candidate, options)
		return acceptErr
	})
	return accepted, err
}

func acceptPrivateUpgradeWithinCommit(ctx context.Context, root taskdir.RootPin, candidate drainrecord.Record, options Options) (drainrecord.Record, error) {
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return drainrecord.Record{}, err
	}
	current, found, err := bootstraprecord.Read(root.Root())
	if err != nil {
		return drainrecord.Record{}, err
	}
	if found && (current.DrainV1 != nil || current.Restart != nil || bootstraprecord.RuntimePending(current)) {
		return drainrecord.Record{}, ErrPrivateSupervisorTransitionIncomplete
	}
	if _, retained, readErr := upgradeview.Observe(ctx, root, candidate.OperationID); readErr != nil || retained {
		return drainrecord.Record{}, prooferr.Classify(upgradestate.ErrPrivateUpgradeOperation, readErr)
	}
	fresh, err := generationfacts.Load(root.Root())
	if err != nil {
		return drainrecord.Record{}, err
	}
	complete, err := fresh.Complete(candidate.Predecessor, false)
	if err != nil || !complete || fresh.Published != candidate.Predecessor {
		return drainrecord.Record{}, prooferr.Classify(ErrPrivateSupervisorTransitionIncomplete, err)
	}
	writeErr := writePrivateUpgrade(root.Root(), candidate, found)
	return drainproof.Winner(root, candidate, writeErr)
}

func AdvancePrivateUpgradeDrainWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	return inspectPrivateUpgradeDrain(ctx, root, op, options, true)
}

// CheckPrivateUpgradeDrainWithLock checks the same live queue as Advance,
// without issuing installation permission or caching readiness.
func CheckPrivateUpgradeDrainWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	return inspectPrivateUpgradeDrain(ctx, root, op, options, false)
}

func inspectPrivateUpgradeDrain(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options, advance bool) (upgradestate.PrivateUpgradeObservation, error) {
	if op == "" {
		return upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation
	}
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	record, found, err := drainread.Read(root, op)
	if err != nil || !found {
		return upgradestate.PrivateUpgradeObservation{}, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if err = record.RequireOwner(options.CoordinatedUpgrade); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if record.Phase == upgradestate.UpgradeAbandoning {
		return record.Observation(), upgradestate.Pending("abandonment_pending", nil)
	}
	if !advance && (record.Mode != upgradestate.UpgradeOperationRequired || record.Phase != upgradestate.UpgradeDraining) {
		return upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation
	}
	if record.Phase != upgradestate.UpgradeDraining {
		return drainproof.Acknowledge(root, record.Observation())
	}
	record, err = checkPrivateUpgradeQueue(ctx, root, record, options)
	if err != nil {
		return record.Observation(), err
	}
	if !advance {
		return drainproof.Acknowledge(root, record.Observation())
	}
	updated := record
	updated.Phase = upgradestate.UpgradeAuthorized
	if record.Mode == upgradestate.UpgradeOperationRequired {
		updated.Phase = upgradestate.UpgradeAwaitingInstallation
	}
	if err = replacePrivateUpgrade(ctx, root, record, updated, options); err != nil {
		return record.Observation(), err
	}
	return updated.Observation(), nil
}

func checkPrivateUpgradeQueue(ctx context.Context, root taskdir.RootPin, record drainrecord.Record, options Options) (drainrecord.Record, error) {
	client, record, err := preparePrivateUpgradeDrainPredecessor(ctx, root, record, options)
	if err != nil {
		return record, err
	}
	authErr := client.authorizePrivateMigrationQueue(ctx, root.Root(), client)
	if closeErr := client.CloseAfterPending(authErr); authErr != nil || closeErr != nil {
		return record, errors.Join(authErr, closeErr)
	}
	return record, nil
}
