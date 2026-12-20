package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/birthfuture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainproof"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/upgradebirth"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/reselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/upgradepair"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func requirePrivateUpgradeAuthority(ctx context.Context, root taskdir.RootPin, options Options) error {
	if options.PrivateGenerationGuard == nil {
		return ErrInfrastructureOwnerRequired
	}
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return err
	}
	return controlpin.Check(ctx, root)
}

func BeginPrivateUpgradeWithLock(ctx context.Context, root taskdir.RootPin, mode upgradestate.UpgradeMode, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if mode != upgradestate.UpgradeReactive && mode != upgradestate.UpgradeOperationRequired {
		return upgradestate.PrivateUpgradeObservation{}, protocol.ErrBinding
	}
	if record, found, err := drainread.Read(root, ""); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	} else if found {
		// A retried begin reports this fence as accepted, so a drain whose
		// publication never reached its barrier is acknowledged first.
		if err = recordfile.Acknowledge(filepath.Join(root.Root(), privatepath.SupervisorDirectory)); err != nil {
			return upgradestate.PrivateUpgradeObservation{}, err
		}
		err = guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error { return controlpin.Check(ctx, root) })
		return record.Observation(), err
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
	id, err := randomid.NewRandomID()
	if err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	candidate := drainrecord.Record{Root: drainread.Subject(root), Predecessor: facts.Published, OperationID: upgradestate.UpgradeOperationID("upgrade-v1:" + id), Mode: mode, Phase: upgradestate.UpgradeDraining}
	accepted, err := commitPrivateUpgradeBegin(ctx, root, candidate, options)
	if accepted.OperationID == "" {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	return accepted.Observation(), err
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

func writePrivateUpgrade(root string, record drainrecord.Record, replace bool) error {
	if err := drainrecord.Validate(root, record); err != nil {
		return err
	}
	data, err := controlrecord.MarshalCanonical(bootstraprecord.Record{SchemaVersion: task.SchemaVersion, DrainV1: &record})
	if err != nil {
		return err
	}
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	if !replace {
		return recordfile.Publish(base, bootstraprecord.Path(root), data)
	}
	return recordfile.Replace(base, bootstraprecord.Path(root), ".private-upgrade-", "private upgrade journal", data, true)
}

func replacePrivateUpgrade(ctx context.Context, root taskdir.RootPin, expected, replacement drainrecord.Record, options Options) error {
	if err := drainrecord.ValidateTransition(expected, replacement); err != nil {
		return err
	}
	return guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error {
		if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
			return err
		}
		current, found, err := drainread.Read(root, expected.OperationID)
		if err != nil || !found || current != expected {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		return writePrivateUpgradeReplacement(root, replacement)
	})
}

func writePrivateUpgradeReplacement(root taskdir.RootPin, replacement drainrecord.Record) error {
	writeErr := writePrivateUpgrade(root.Root(), replacement, true)
	_, err := drainproof.Winner(root, replacement, writeErr)
	return err
}

// Only this writer may replace a missing candidate before the migration owner
// has accepted a target. Ordinary upgrade progress remains strictly immutable.
func reselectPrivateUpgradePair(ctx context.Context, root taskdir.RootPin, expected, replacement drainrecord.Record, options Options) error {
	if err := drainrecord.ValidateReselection(expected, replacement); err != nil {
		return err
	}
	return guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error {
		if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
			return err
		}
		current, found, err := drainread.Read(root, expected.OperationID)
		if err != nil || !found || current != expected {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		eligible, err := reselection.Eligible(root.Root(), expected, func(aliasPresent bool) error {
			return validatePrivateUpgradeReselectionConfig(root.Root(), expected.Predecessor, aliasPresent, options)
		})
		if err != nil || !eligible {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		if err = upgradepair.Validate(replacement.SelectedPair); err != nil {
			return err
		}
		return writePrivateUpgradeReplacement(root, replacement)
	})
}

func validatePrivateUpgradeReselectionConfig(root string, predecessor supervisorref.SupervisorRef, aliasPresent bool, options Options) error {
	options, err := optionsForSavedBinding(predecessor, options)
	if err != nil {
		return err
	}
	if err = validateSavedPrivateProbeConfig(root, predecessor, options); err != nil || aliasPresent {
		// The generation owner already authenticated an alias. Primary config
		// may contain the callback replacement that alias preparation owns.
		return err
	}
	client, err := NewClient(predecessor, options)
	if err != nil {
		return err
	}
	authenticated, configErr := client.runtimeConfigAuthenticated()
	closeErr := client.Close()
	if !authenticated {
		return prooferr.Classify(protocol.ErrBinding, configErr, closeErr)
	}
	return errors.Join(configErr, closeErr)
}

func AdvancePrivateUpgradeDrainWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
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
	if record.Phase != upgradestate.UpgradeDraining {
		return drainproof.Acknowledge(root, record.Observation())
	}
	client, record, err := preparePrivateUpgradeDrainPredecessor(ctx, root, record, options)
	if err != nil {
		return record.Observation(), err
	}
	authErr := client.authorizePrivateMigrationQueue(ctx, root.Root(), client)
	if closeErr := client.CloseAfterPending(authErr); authErr != nil || closeErr != nil {
		return record.Observation(), errors.Join(authErr, closeErr)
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

func AuthorizePrivateUpgradeCompletionWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	if op == "" {
		return upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation
	}
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	if observed, found, err := upgradeview.Observe(ctx, root, op); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	} else if found && observed.Completed {
		return drainproof.Acknowledge(root, observed)
	}
	record, found, err := drainread.Read(root, op)
	if err != nil || !found {
		return upgradestate.PrivateUpgradeObservation{}, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if record.Phase == upgradestate.UpgradeAuthorized || record.Phase == upgradestate.UpgradeMigrating {
		return drainproof.Acknowledge(root, record.Observation())
	}
	if record.Phase != upgradestate.UpgradeAwaitingInstallation {
		return record.Observation(), upgradestate.Pending("drain_incomplete", nil)
	}
	updated := record
	updated.Phase = upgradestate.UpgradeAuthorized
	updated.CompletionAuthorization = drainrecord.OperationRef{OperationID: op}
	if err = replacePrivateUpgrade(ctx, root, record, updated, options); err != nil {
		return record.Observation(), err
	}
	return updated.Observation(), nil
}

func preparePrivateUpgradePredecessor(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, options Options) (*Client, error) {
	client, err := bindRecordedPredecessorTransport(ctx, root.Root(), drain.Predecessor, options)
	if err != nil {
		return nil, err
	}
	observation, probeErr := client.ObservePrivateEndpoint(ctx)
	if probeErr != nil || !observation.ready() {
		return nil, errors.Join(upgradestate.Pending("predecessor_unavailable", probeErr), client.CloseAfterPending(probeErr))
	}
	return client, nil
}

// CompletePrivateUpgradeWithLock consumes existing authorization only. Plain
// ensure may resume it after a lost acknowledgement; it cannot authorize it.
func CompletePrivateUpgradeWithLock(ctx context.Context, root taskdir.RootPin, op upgradestate.UpgradeOperationID, selectPair CompatiblePairSelector, options Options) (_ *Client, observation upgradestate.PrivateUpgradeObservation, resultErr error) {
	if op == "" {
		return nil, observation, upgradestate.ErrPrivateUpgradeOperation
	}
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return nil, observation, err
	}
	observed, found, err := upgradeview.Observe(ctx, root, op)
	if err != nil || !found {
		return nil, observation, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if observed.Completed {
		observed, err = drainproof.Acknowledge(root, observed)
		return nil, observed, err
	}
	drain, found, err := drainread.Read(root, op)
	if err != nil || !found {
		return nil, observation, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	observation = drain.Observation()
	if drain.Phase != upgradestate.UpgradeAuthorized && drain.Phase != upgradestate.UpgradeMigrating {
		return nil, observation, upgradestate.Pending("completion_not_authorized", nil)
	}
	if _, ok := options.DaemonWaitOwner.(DaemonWaitSettlementOwner); !ok {
		return nil, observation, ErrInfrastructureOwnerRequired
	}
	return resumeAuthorizedPrivateUpgrade(ctx, root, drain, selectPair, options)
}

func resumeAuthorizedPrivateUpgrade(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, selectPair CompatiblePairSelector, options Options) (*Client, upgradestate.PrivateUpgradeObservation, error) {
	observation := drain.Observation()
	pending, present, err := migrationjournal.Read(filepath.Join(root.Root(), privatepath.SupervisorDirectory))
	if err != nil {
		return nil, observation, err
	}
	if !present && drain.Phase == upgradestate.UpgradeMigrating {
		completed, finishErr := finishRecordedPrivateUpgrade(ctx, root, drain, options)
		return nil, completed, finishErr
	}
	if !present {
		drain, pending, err = preparePrivateUpgradeMigration(ctx, root, drain, selectPair, options)
		if err != nil {
			return nil, observation, err
		}
	}
	drain, err = linkPrivateUpgradeMigration(ctx, root, drain, pending, options)
	if err != nil {
		return nil, observation, err
	}
	if pending.UpgradeGeneration.Completed {
		if err = commitPrivateUpgradeCompletion(ctx, root.Root(), pending, options); err != nil {
			return nil, drain.Observation(), err
		}
		completed, found, readErr := upgradeview.Observe(ctx, root, drain.OperationID)
		if readErr != nil || !found {
			return nil, drain.Observation(), prooferr.Classify(protocol.ErrBinding, readErr)
		}
		cleanupErr := retirePrivateRecoveryBinding(ctx, root.Root(), pending.UpgradeGeneration.Target, nil, options.PrivateGenerationGuard)
		return nil, completed, cleanupErr
	}
	return completeLinkedPrivateUpgrade(ctx, root, drain, pending, options)
}

func preparePrivateUpgradeMigration(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, selector CompatiblePairSelector, options Options) (_ drainrecord.Record, _ migration.Record, resultErr error) {
	drain, err := selectPrivateUpgradePair(ctx, root, drain, selector, options)
	if err != nil {
		return drain, migration.Record{}, err
	}
	client, err := preparePrivateUpgradeTarget(ctx, root, drain, options)
	if err != nil {
		return drain, migration.Record{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	boot, err := bootid.Current()
	if err != nil {
		return drain, migration.Record{}, err
	}
	pending := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(drain.Predecessor), Successor: migration.ForBinding(client.Binding()), UpgradeGeneration: migration.UpgradeGeneration{OperationID: drain.OperationID, Root: drain.Root, Predecessor: drain.Predecessor, Mode: drain.Mode, Target: client.Binding(), LegacyBootID: boot}}
	err = publishPrivateMigrationStateContext(ctx, filepath.Join(root.Root(), privatepath.SupervisorDirectory), pending, options.PrivateGenerationGuard)
	return drain, pending, err
}

func linkPrivateUpgradeMigration(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, pending migration.Record, options Options) (drainrecord.Record, error) {
	if err := validatePrivateUpgradeMigration(ctx, root, pending); err != nil {
		return drain, err
	}
	if drain.Phase == upgradestate.UpgradeMigrating {
		return drain, nil
	}
	updated := drain
	updated.Phase = upgradestate.UpgradeMigrating
	updated.MigrationReference = drainrecord.OperationRef{OperationID: drain.OperationID}
	if err := replacePrivateUpgrade(ctx, root, drain, updated, options); err != nil {
		return drain, err
	}
	return updated, nil
}

func completeLinkedPrivateUpgrade(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, pending migration.Record, options Options) (_ *Client, _ upgradestate.PrivateUpgradeObservation, resultErr error) {
	options, err := optionsForSavedBinding(pending.UpgradeGeneration.Target, options)
	if err != nil {
		return nil, drain.Observation(), err
	}
	client, err := prepareExactPublishedPair(ctx, pending.UpgradeGeneration.Target, options)
	if err != nil {
		return nil, drain.Observation(), err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr))
		}
	}()
	if err = client.MigratePrivateSupervisorWithLock(ctx, root.Root()); err != nil {
		return nil, drain.Observation(), fmt.Errorf("advance authorized upgrade generation: %w", err)
	}
	completed, found, err := upgradeview.Observe(ctx, root, drain.OperationID)
	if err != nil || !found || !completed.Completed {
		return nil, drain.Observation(), prooferr.Classify(protocol.ErrBinding, err)
	}
	return client, completed, nil
}

// A crash after migration-history commit and compare-and-remove can leave only
// Drain. The exact immutable completion and published target own its cleanup;
// no selected executable is opened and no native work is repeated.
func finishRecordedPrivateUpgrade(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, options Options) (upgradestate.PrivateUpgradeObservation, error) {
	base := filepath.Join(root.Root(), privatepath.SupervisorDirectory)
	history, _, err := migrationhistory.Read(base)
	if err != nil {
		return drain.Observation(), err
	}
	for _, record := range history.Migrations {
		if record.UpgradeGeneration.OperationID != drain.OperationID {
			continue
		}
		if err = validatePrivateUpgradeMigration(ctx, root, record); err != nil {
			return drain.Observation(), err
		}
		err = guardPrivateGeneration(ctx, root.Root(), options.PrivateGenerationGuard, func() error {
			complete, readErr := migrationhistory.CompletionRecorded(root.Root(), base, record.UpgradeGeneration.Target, record)
			if readErr != nil || !complete {
				return prooferr.Classify(protocol.ErrBinding, readErr)
			}
			// The fence is unlinked on this completion evidence alone.
			if ackErr := recordfile.Acknowledge(base); ackErr != nil {
				return ackErr
			}
			return clearPrivateUpgradeWithinCommit(ctx, root, drain)
		})
		if err != nil {
			return drain.Observation(), err
		}
		completed := drain.Observation()
		completed.Completed = true
		return completed, nil
	}
	return drain.Observation(), upgradestate.Pending("migration_evidence_missing", protocol.ErrBinding)
}

func selectPrivateUpgradePair(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, selector CompatiblePairSelector, options Options) (drainrecord.Record, error) {
	reselect := drain.SelectedPair != (drainrecord.Pair{})
	if reselect {
		eligible, err := reselection.Eligible(root.Root(), drain, func(aliasPresent bool) error {
			return validatePrivateUpgradeReselectionConfig(root.Root(), drain.Predecessor, aliasPresent, options)
		})
		if err != nil || !eligible {
			return drain, err
		}
	}
	// Full application quiescence precedes target selection and callback I/O.
	previous, err := preparePrivateUpgradePredecessor(ctx, root, drain, options)
	if err != nil {
		return drain, err
	}
	authErr := previous.authorizePrivateMigrationQueue(ctx, root.Root(), previous)
	if closeErr := previous.CloseAfterPending(authErr); authErr != nil || closeErr != nil {
		return drain, errors.Join(authErr, closeErr)
	}
	if selector == nil {
		return drain, protocol.ErrConfiguration
	}
	client, daemon, err := selector(ctx)
	if err != nil {
		return drain, err
	}
	updated := drain
	updated.SelectedPair = drainrecord.Pair{ClientExecutable: client, DaemonExecutable: daemon}
	if err = upgradepair.Validate(updated.SelectedPair); err != nil {
		return drain, err
	}
	if reselect {
		err = reselectPrivateUpgradePair(ctx, root, drain, updated, options)
	} else {
		err = replacePrivateUpgrade(ctx, root, drain, updated, options)
	}
	if err != nil {
		return drain, err
	}
	return updated, nil
}

type (
	privateUpgradeCallbackKey struct{}
	privateUpgradeCallback    struct {
		root  taskdir.RootPin
		drain drainrecord.Record
	}
)

func preparePrivateUpgradeTarget(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, options Options) (_ *Client, resultErr error) {
	options, err := optionsForSavedBinding(drain.Predecessor, options)
	if err != nil {
		return nil, err
	}
	client, err := Bind(ctx, drain.SelectedPair.ClientExecutable, drain.Predecessor.ConfigPath, options)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	if err = attachPrivateDaemon(client, drain.SelectedPair.DaemonExecutable); err != nil {
		return nil, err
	}
	callbackContext := context.WithValue(ctx, privateUpgradeCallbackKey{}, privateUpgradeCallback{root: root, drain: drain})
	prepared, err := preparePrivateInstalledCallback(callbackContext, root.Root(), client)
	if err != nil {
		return nil, err
	}
	if prepared != client {
		return prepared, nil
	}
	// The caller receives an independently owned client, not a closed handle.
	return prepareExactPublishedPair(ctx, client.Binding(), options)
}

func (c *Client) recoverPrivateCallbackPredecessor(ctx context.Context, root string, published supervisorref.SupervisorRef, previous *Client) (*Client, bool, error) {
	if scoped, err := privateUpgradeCallbackPredecessor(ctx, root, previous); scoped {
		return previous, false, err
	}
	return c.recoverStoppedPrivateCallback(ctx, root, published, previous)
}

func privateUpgradeCallbackPredecessor(ctx context.Context, root string, previous *Client) (bool, error) {
	scope, ok := ctx.Value(privateUpgradeCallbackKey{}).(privateUpgradeCallback)
	if !ok {
		return false, nil
	}
	if scope.root.Root() != root || scope.drain.Phase != upgradestate.UpgradeAuthorized || scope.drain.SelectedPair == (drainrecord.Pair{}) {
		return true, protocol.ErrBinding
	}
	if err := requirePrivateUpgradeAuthority(ctx, scope.root, previous.options); err != nil {
		return true, err
	}
	current, found, err := drainread.Read(scope.root, scope.drain.OperationID)
	if err != nil || !found || current != scope.drain {
		return true, prooferr.Classify(protocol.ErrBinding, err)
	}
	observation, err := previous.ObservePrivateEndpoint(ctx)
	if err != nil || !observation.ready() {
		return true, errors.Join(upgradestate.Pending("predecessor_unavailable", nil), err)
	}
	return true, nil
}

func validatePrivateUpgradeMigration(ctx context.Context, root taskdir.RootPin, record migration.Record) error {
	u := record.UpgradeGeneration
	if u.OperationID == "" {
		return protocol.ErrBinding
	}
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return err
	}
	if err := controlpin.Check(ctx, root); err != nil {
		return err
	}
	drain, found, err := drainread.Read(root, u.OperationID)
	if err != nil || !found {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if !drain.MatchesGeneration(u) {
		return protocol.ErrBinding
	}
	return drainrecord.ValidateRecoveredPredecessor(drain.PredecessorStart, record)
}

func (c *Client) requirePrivateUpgradePredecessorClosed(ctx context.Context, base string, record migration.Record) error {
	if record.LegacyStopped {
		return nil
	}
	owner, ok := c.options.DaemonWaitOwner.(DaemonWaitSettlementOwner)
	if !ok {
		return ErrInfrastructureOwnerRequired
	}
	process, err := processidentity.NewProcessRef(record.LegacyPID, record.LegacyProcessStart)
	if err != nil {
		return err
	}
	owned, closed, err := owner.ObserveDaemonWait(ctx, filepath.Dir(base), process)
	if err != nil {
		return err
	}
	if !owned && closed {
		return protocol.ErrBinding
	}
	if owned && !closed {
		return upgradestate.Pending("predecessor_wait_pending", nil)
	}
	boot, err := bootid.Current()
	if err != nil {
		return err
	}
	switch bootid.Compare(record.UpgradeGeneration.LegacyBootID, boot) {
	case bootid.Different:
		return nil
	case bootid.Unknown:
		return upgradestate.Pending("predecessor_boot_unknown", nil)
	case bootid.Same:
		absent, err := c.privateProcessUnavailable(processid.Identity{PID: record.LegacyPID, StartToken: record.LegacyProcessStart})
		if err != nil || !absent {
			return upgradestate.Pending("predecessor_process_pending", err)
		}
		return nil
	default:
		return protocol.ErrBinding
	}
}

type privateUpgradeStart struct {
	root   taskdir.RootPin
	record migration.Record
}

func (scope *privateUpgradeStart) authorizeStart(ctx context.Context, root string) error {
	if scope == nil || root != scope.root.Root() || !scope.record.LegacyStopped || !scope.record.UpgradeGeneration.AcceptedStart || scope.record.UpgradeGeneration.SuccessorPID != 0 {
		return protocol.ErrBinding
	}
	if err := validatePrivateUpgradeMigration(ctx, scope.root, scope.record); err != nil {
		return err
	}
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	current, found, err := migrationjournal.Read(base)
	if err != nil || !found || current != scope.record {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	// The accepted record is the only authority for starting this successor.
	return recordfile.Acknowledge(base)
}

func (c *Client) completePrivateUpgradeMigration(ctx context.Context, root, base string, pending migration.Record) error {
	pin, err := controlpin.Read(ctx, root)
	if err != nil {
		return err
	}
	if err = validatePrivateUpgradeMigration(ctx, pin, pending); err != nil {
		return err
	}
	if !pending.LegacyStopped {
		return upgradestate.Pending("predecessor_shutdown_pending", nil)
	}
	if !pending.UpgradeGeneration.AcceptedStart {
		pending, err = c.startPrivateUpgradeSuccessor(ctx, pin, base, pending)
		if err != nil {
			return err
		}
	}
	if pending.UpgradeGeneration.SuccessorPID == 0 {
		return upgradestate.Pending("successor_birth_unknown", protocol.ErrUnknown)
	}
	if err = c.verifyPrivateUpgradeSuccessor(ctx, root, pending); err != nil {
		return err
	}
	if !pending.UpgradeGeneration.Completed {
		completed := pending
		completed.UpgradeGeneration.Completed = true
		if err = replacePrivateMigrationRecordContext(ctx, base, pending, completed, c.options.PrivateGenerationGuard); err != nil {
			return err
		}
		pending = completed
	}
	if err = commitPrivateUpgradeCompletion(ctx, root, pending, c.options); err != nil {
		return err
	}
	return retirePrivateRecoveryBinding(ctx, root, c.Binding(), nil, c.options.PrivateGenerationGuard)
}

func (c *Client) startPrivateUpgradeSuccessor(ctx context.Context, root taskdir.RootPin, base string, pending migration.Record) (migration.Record, error) {
	if pending.UpgradeGeneration.AcceptedStart {
		return pending, upgradestate.Pending("successor_start_already_accepted", protocol.ErrUnknown)
	}
	if c.options.DaemonStartGuard == nil {
		return pending, ErrInfrastructureOwnerRequired
	}
	if _, ok := c.options.DaemonWaitOwner.(DaemonWaitBirthOwner); !ok {
		return pending, ErrInfrastructureOwnerRequired
	}
	if _, ok := c.options.DaemonWaitOwner.(DaemonWaitSettlementOwner); !ok {
		return pending, ErrInfrastructureOwnerRequired
	}
	if err := c.requirePrivateUpgradePreAcceptance(ctx, root, pending); err != nil {
		return pending, err
	}
	if err := c.preparePrivateDaemonStart(ctx, root.Root()); err != nil {
		return pending, fmt.Errorf("prepare accepted upgrade successor: %w", err)
	}
	accepted := pending
	accepted.UpgradeGeneration.AcceptedStart = true
	if err := replacePrivateMigrationRecordContext(ctx, base, pending, accepted, c.options.PrivateGenerationGuard); err != nil {
		return pending, c.settlePrivateUpgradeAcceptanceFault(context.WithoutCancel(ctx), root, pending, accepted, err)
	}
	scope := &privateUpgradeStart{root: root, record: accepted}
	started, startErr := startDaemonWithAuthorization(ctx, root.Root(), c.runtimeBinding.DaemonExecutable, c.binding.ConfigPath, base, c.options, scope)
	if started.done != nil {
		// The actual Start owns birth settlement even after caller cancellation.
		updated, birthErr := c.recordPrivateUpgradeBirth(context.WithoutCancel(ctx), base, accepted, started)
		return updated, errors.Join(startErr, birthErr)
	}
	if !started.attempted || started.notStarted {
		// This still-live caller knows the canonical Start callback was not
		// entered. Crash/unknown Start never receives this rollback permission.
		settleErr := c.releasePrivateUpgradeUnstarted(context.WithoutCancel(ctx), root, base, accepted, pending, started)
		return pending, errors.Join(startErr, settleErr)
	}
	return accepted, errors.Join(upgradestate.Pending("successor_birth_unknown", protocol.ErrUnknown), startErr)
}

func (c *Client) requirePrivateUpgradePreAcceptance(ctx context.Context, root taskdir.RootPin, expected migration.Record) error {
	if err := requirePrivateUpgradeAuthority(ctx, root, c.options); err != nil {
		return err
	}
	if !expected.LegacyStopped {
		return protocol.ErrBinding
	}
	if err := validatePrivateUpgradeMigration(ctx, root, expected); err != nil {
		return err
	}
	current, found, err := migrationjournal.Read(filepath.Join(root.Root(), privatepath.SupervisorDirectory))
	if err != nil || !found || current != expected {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

// Only the still-live caller before canonical Start can enter this settlement.
// EX protects the exact pre-acceptance snapshot from another legitimate writer.
// Reading/resetting after guard return avoids nesting the resident commit lock.
func (c *Client) settlePrivateUpgradeAcceptanceFault(ctx context.Context, root taskdir.RootPin, before, accepted migration.Record, writeErr error) error {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return errors.Join(writeErr, err)
	}
	if err := controlpin.Check(ctx, root); err != nil {
		return errors.Join(writeErr, err)
	}
	base := filepath.Join(root.Root(), privatepath.SupervisorDirectory)
	winner, found, readErr := migrationjournal.Read(base)
	if readErr != nil || !found {
		return prooferr.Classify(protocol.ErrBinding, writeErr, readErr)
	}
	if winner == before {
		return writeErr
	}
	if winner != accepted {
		return prooferr.Classify(protocol.ErrBinding, writeErr)
	}
	// Known for this exact live path: the canonical starter was never invoked.
	neverInvoked := privateDaemonStart{}
	rollbackErr := c.releasePrivateUpgradeUnstarted(ctx, root, base, accepted, before, neverInvoked)
	return errors.Join(writeErr, rollbackErr)
}

// This rollback consumes only live proof that canonical Start was not invoked
// or definitively did not launch. Generic progress replacement cannot remove
// acceptance, including after a crash.
func (c *Client) releasePrivateUpgradeUnstarted(ctx context.Context, root taskdir.RootPin, base string, expected, replacement migration.Record, started privateDaemonStart) error {
	if started.done != nil || started.attempted && !started.notStarted {
		return protocol.ErrBinding
	}
	accepted := replacement
	accepted.UpgradeGeneration.AcceptedStart = true
	if accepted != expected {
		return protocol.ErrBinding
	}
	return guardPrivateGeneration(ctx, root.Root(), c.options.PrivateGenerationGuard, func() error {
		if err := validatePrivateUpgradeMigration(ctx, root, expected); err != nil {
			return err
		}
		writeErr := replacePrivateMigrationRecord(base, expected, replacement)
		return migrationjournal.SettleWrite(base, expected, replacement, writeErr)
	})
}

func (c *Client) recordPrivateUpgradeBirth(ctx context.Context, base string, pending migration.Record, started privateDaemonStart) (migration.Record, error) {
	birth, err := birthfuture.Await(ctx, started.birthReady, started.birth)
	if err != nil {
		return pending, upgradestate.Pending("successor_birth_unknown", err)
	}
	boot, err := bootid.Current()
	if err != nil {
		return pending, err
	}
	updated := pending
	updated.UpgradeGeneration.SuccessorPID = birth.PID()
	updated.UpgradeGeneration.SuccessorProcessStart = birth.StartToken()
	updated.UpgradeGeneration.SuccessorBootID = boot
	if err = replacePrivateMigrationRecordContext(ctx, base, pending, updated, c.options.PrivateGenerationGuard); err != nil {
		return pending, err
	}
	return updated, nil
}

func (c *Client) verifyPrivateUpgradeSuccessor(ctx context.Context, root string, record migration.Record) error {
	birth, err := upgradebirth.Successor(ctx, root, record, c.observeUpgradeWait)
	if err != nil {
		return err
	}
	if err = waitPrivateReadyWithProbe(ctx, c, c.options.ObservationTimeout, false, c.runtimeRestartReadiness); err != nil {
		return err
	}
	pid, found, err := c.privateDaemonPID()
	if err != nil || !found || pid != birth.PID() {
		return upgradestate.Pending("successor_pid_mismatch", err)
	}
	present, err := processwatch.ProcessPresent(birth)
	if err != nil || !present {
		return upgradestate.Pending("successor_not_ready", err)
	}
	return nil
}

func (c *Client) observeUpgradeWait(ctx context.Context, root string, birth processidentity.ProcessRef) (bool, bool, error) {
	owner, ok := c.options.DaemonWaitOwner.(DaemonWaitSettlementOwner)
	if !ok {
		return false, false, ErrInfrastructureOwnerRequired
	}
	return owner.ObserveDaemonWait(ctx, root, birth)
}

func commitPrivateUpgradeCompletion(ctx context.Context, root string, pending migration.Record, options Options) error {
	if !pending.UpgradeGeneration.Completed {
		return protocol.ErrBinding
	}
	pin, err := controlpin.Read(ctx, root)
	if err != nil {
		return err
	}
	if err = validatePrivateUpgradeMigration(ctx, pin, pending); err != nil {
		return err
	}
	drain, found, err := drainread.Read(pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found || drain.Phase != upgradestate.UpgradeMigrating {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return guardPrivateGeneration(ctx, root, options.PrivateGenerationGuard, func() error {
		return commitPrivateUpgradePublicationWithinGuard(ctx, pin, drain, pending)
	})
}

func commitPrivateUpgradePublicationWithinGuard(ctx context.Context, pin taskdir.RootPin, drain drainrecord.Record, pending migration.Record) error {
	if err := validatePrivateUpgradeMigration(ctx, pin, pending); err != nil {
		return err
	}
	root := pin.Root()
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	current, found, err := migrationjournal.Read(base)
	if err != nil || !found || current != pending {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	publication := identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: pending.UpgradeGeneration.Target}
	data, err := controlrecord.MarshalCanonical(publication)
	if err != nil {
		return err
	}
	if err = recordfile.Publish(base, identityrecord.PublicationPath(root), data); err != nil {
		return err
	}
	if err = publishPrivateIdentityPublicationValidated(root, publication); err != nil {
		return err
	}
	if err = appendPrivateMigrationHistory(base, pending); err != nil {
		return err
	}
	if err = clearPrivateMigrationRecord(base, pending); err != nil {
		return err
	}
	return clearPrivateUpgradeWithinCommit(ctx, pin, drain)
}

// clearPrivateUpgradeWithinCommit is used only after native completion and
// completed history are durable. Generic startup and identity clear never call it.
func clearPrivateUpgradeWithinCommit(ctx context.Context, root taskdir.RootPin, expected drainrecord.Record) error {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return err
	}
	if err := controlpin.Check(ctx, root); err != nil {
		return err
	}
	current, found, err := drainread.Read(root, expected.OperationID)
	if err != nil || !found || current != expected {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if err = os.Remove(bootstraprecord.Path(root.Root())); err != nil {
		return fmt.Errorf("%w: clear completed upgrade fence: %w", protocol.ErrConfiguration, err)
	}
	return recordfile.SyncDirectory(filepath.Join(root.Root(), privatepath.SupervisorDirectory))
}
