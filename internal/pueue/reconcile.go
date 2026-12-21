package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

var (
	ErrHistoricalTargetUnsupported = prooferr.NewVerdict("unsupported historical private supervisor target")
	ErrHistoricalTargetNotReady    = prooferr.NewVerdict("historical private supervisor target is current but not ready")
)

func refusePendingPrivateRestart(root string) error {
	record, _, err := bootstraprecord.Read(root)
	if err != nil {
		return recoveryfault.Migration("state_unreadable", err)
	}
	if bootstraprecord.RuntimePending(record) {
		return restartstate.ErrPrivateRuntimeRestartPending
	}
	if record.DrainV1 != nil {
		return upgradestate.ErrPrivateUpgradePending
	}
	if record.Restart != nil {
		return recoveryfault.Migration("transition_pending", protocol.ErrBinding)
	}
	return nil
}

// New generic preparation checks fence only the upgrade variant. Existing
// pair/runtime restart owners retain their original recovery and error order.
func refusePendingPrivateUpgrade(root string) error {
	record, _, err := bootstraprecord.Read(root)
	if err != nil {
		return recoveryfault.Migration("state_unreadable", err)
	}
	if record.DrainV1 != nil {
		return upgradestate.ErrPrivateUpgradePending
	}
	return nil
}

func validatePrivateRestartPublication(root string, binding supervisorref.SupervisorRef) error {
	record, _, err := bootstraprecord.Read(root)
	if err != nil {
		return recoveryfault.Migration("state_unreadable", err)
	}
	if bootstraprecord.RuntimePending(record) {
		return restartstate.ErrPrivateRuntimeRestartPending
	}
	if record.DrainV1 != nil {
		return upgradestate.ErrPrivateUpgradePending
	}
	if record.Restart != nil && record.Restart.Target != binding {
		return recoveryfault.Migration("identity_conflict", protocol.ErrBinding)
	}
	return nil
}

// PrivateMigrationTargetsWithLock verifies that an application journal names
// the same successor as the private migration owner. The caller holds the
// bootstrap lock; only the migration owner may replace a reversible target.
func PrivateMigrationTargetsWithLock(root string, target supervisorref.SupervisorRef) (bool, error) {
	if !supervisorroot.IsPrivateConfig(root, target.ConfigPath) {
		return false, protocol.ErrConfiguration
	}
	if err := generationref.Validate(target); err != nil {
		return false, err
	}
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	record, found, err := migrationjournal.Read(base)
	if err != nil || !found {
		return false, err
	}
	if !migrationrecord.MatchesCurrent(record.Successor,
		migrationrecord.ForBinding(target),
		migrationrecord.ForBinding(target)) {
		return false, nil
	}
	// A match lets the application journal commit to this recorded target.
	if err = recordfile.Acknowledge(base); err != nil {
		return false, err
	}
	return true, nil
}

// PrivateMigrationRetargetableWithLock observes whether a journal has never
// authorized shutdown. The caller retains the bootstrap lock; the migration
// owner revalidates the predecessor and replacement before committing.
func PrivateMigrationRetargetableWithLock(root string) (bool, error) {
	if !supervisorroot.IsPrivateConfig(root, supervisorroot.ConfigPath(root)) {
		return false, protocol.ErrConfiguration
	}
	record, found, err := migrationjournal.Read(filepath.Join(root, privatepath.SupervisorDirectory))
	return found && migrationrecord.Retargetable(record), err
}

// PrepareRecordedPrivateMigrationWithLock opens a full target supplied by the
// canonical accepted-record owner. A present private journal must select it
// exactly. Preparation never converts its callback or selects a fallback.
func PrepareRecordedPrivateMigrationWithLock(ctx context.Context, root string, target supervisorref.SupervisorRef, options Options) (*Client, error) {
	if !supervisorroot.IsPrivateConfig(root, target.ConfigPath) {
		return nil, protocol.ErrConfiguration
	}
	if err := generationref.Validate(target); err != nil {
		return nil, err
	}
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	pending, found, err := migrationjournal.Read(base)
	if err != nil {
		return nil, err
	}
	if found && !migrationrecord.MatchesBinding(pending.Successor, target) {
		return nil, recoveryfault.Migration("transition_pending", protocol.ErrBinding)
	}
	if found {
		// The opened client is the recorded target's migration authority.
		if err = recordfile.Acknowledge(base); err != nil {
			return nil, err
		}
	}
	return prepareExactPublishedPair(ctx, target, options)
}

// PublishedPairReconciliation is the clean outcome of one published-pair
// reconciliation attempt. The zero value is no fact and is returned only with
// an error. Deferral facts never authorize a start, unlink, or publication;
// the caller's existing policy decides whether to wait for their owner.
type PublishedPairReconciliation uint8

const (
	// PublishedPairReconciled is a completed repair or a pair that needed none.
	PublishedPairReconciled PublishedPairReconciliation = iota + 1
	// PublishedPairTransitionPending is a clean, readable transition that
	// another owner must finish before this repair may run.
	PublishedPairTransitionPending
	// PublishedPairLiveUnavailable is a live daemon whose published pair
	// cannot be restarted in place.
	PublishedPairLiveUnavailable
)

// ProjectedError is the legacy error for a deferral outcome, keeping each
// existing reason code. A reconciled or zero outcome projects to nil.
func (outcome PublishedPairReconciliation) ProjectedError() error {
	switch outcome {
	case PublishedPairReconciled:
		return nil
	case PublishedPairTransitionPending:
		return recoveryfault.Migration("transition_pending", protocol.ErrBinding)
	case PublishedPairLiveUnavailable:
		return recoveryfault.Migration("published_pair_unavailable_live", protocol.ErrBinding)
	}
	return nil
}

// settlePublishedPairReconciliation applies the release of the attempt's
// client. A close fault discards the outcome; its projected reason stays in
// the error beside the fault.
func settlePublishedPairReconciliation(outcome PublishedPairReconciliation, err, closeErr error) (PublishedPairReconciliation, error) {
	if closeErr == nil {
		return outcome, err
	}
	return 0, errors.Join(err, outcome.ProjectedError(), closeErr)
}

// ReconcilePublishedPrivatePairAttemptWithLock settles recorded restart intent
// before selecting an installed pair for binding-only repair. The caller holds
// the bootstrap lock. This attempt never starts or stops a daemon.
func ReconcilePublishedPrivatePairAttemptWithLock(ctx context.Context, stateRoot string, selectPair CompatiblePairSelector, options Options) (PublishedPairReconciliation, error) {
	if ctx == nil {
		return 0, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := refusePendingPrivateUpgrade(stateRoot); err != nil {
		return 0, err
	}
	if pending, err := restartview.Pending(ctx, stateRoot); err != nil || pending {
		if err != nil {
			return 0, err
		}
		return 0, restartstate.ErrPrivateRuntimeRestartPending
	}
	if _, err := recoverPrivateIdentityPublication(stateRoot); err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	bootstrap, _, err := bootstraprecord.Read(stateRoot)
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil {
		return 0, err
	}
	if bootstrap.Restart != nil {
		// Resumption publishes or retires a generation on this intent alone.
		if err = recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
			return 0, err
		}
		return resumePrivatePairRestart(ctx, stateRoot, published, *bootstrap.Restart, options)
	}
	if !found {
		return PublishedPairReconciled, nil
	}
	identity, found, err := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	if !found {
		return PublishedPairReconciled, nil // Missing provenance belongs to the existing bootstrap owner.
	}
	return reconcilePrivatePairWithWitness(ctx, stateRoot, published, identity, selectPair, options)
}

func reconcilePrivatePairWithWitness(ctx context.Context, stateRoot string, published supervisorref.SupervisorRef, identity migrationrecord.DaemonIdentity, selectPair CompatiblePairSelector, options Options) (outcome PublishedPairReconciliation, resultErr error) {
	missing, err := PrivateSupervisorPairMissing(published)
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	coherent := migrationrecord.MatchesBinding(identity, published)
	if coherent {
		if !missing {
			return PublishedPairReconciled, nil
		}
	} else if published.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
		return 0, recoveryfault.Migration("identity_conflict", protocol.ErrBinding)
	}
	if outcome, err = privatePairReconciliationAllowed(ctx, stateRoot, published); err != nil || outcome != PublishedPairReconciled {
		return outcome, err
	}
	candidate, allowed, err := selectPrivateReconciliationCandidate(ctx, stateRoot, published, selectPair)
	if err != nil || allowed != PublishedPairReconciled {
		return allowed, err
	}
	if !coherent && !migrationrecord.MatchesBinding(identity, candidate) {
		return 0, recoveryfault.Migration("identity_conflict", protocol.ErrBinding)
	}
	client, err := prepareExactPublishedPair(ctx, candidate, options)
	if err != nil {
		return 0, recoveryfault.Migration("predecessor_pair_unavailable", err)
	}
	defer func() {
		outcome, resultErr = settlePublishedPairReconciliation(outcome, resultErr, client.CloseAfterPending(resultErr))
	}()
	if !coherent {
		// The launch witness already names this exact pair. Only the erroneous
		// binding changes; daemon provenance and task records remain untouched.
		return reconciledOutcome(replaceReconciledPrivateBindingContext(ctx, stateRoot, published, candidate, options.PrivateGenerationGuard))
	}
	observation, err := client.availableForTransition(ctx, false)
	if err != nil {
		return 0, recoveryfault.Migration("observation_failed", err)
	}
	if observation.ready() {
		return PublishedPairLiveUnavailable, nil
	}
	return 0, recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrBinding)
}

func selectPrivateReconciliationCandidate(ctx context.Context, root string, published supervisorref.SupervisorRef, selectPair CompatiblePairSelector) (supervisorref.SupervisorRef, PublishedPairReconciliation, error) {
	if published.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
		return supervisorref.SupervisorRef{}, 0, recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrBinding)
	}
	if selectPair == nil {
		return supervisorref.SupervisorRef{}, 0, protocol.ErrConfiguration
	}
	client, daemon, err := selectPair(ctx)
	if err != nil {
		return supervisorref.SupervisorRef{}, 0, err
	}
	candidate := published
	candidate.ClientExecutable, candidate.DaemonExecutable = client, daemon
	allowed, err := privatePairHistoryUnreferenced(ctx, root, candidate)
	return candidate, allowed, err
}

func reconciledOutcome(err error) (PublishedPairReconciliation, error) {
	if err != nil {
		return 0, err
	}
	return PublishedPairReconciled, nil
}

func resumePrivatePairRestart(ctx context.Context, root string, published supervisorref.SupervisorRef, intent bootstraprecord.PairRestartIntent, options Options) (outcome PublishedPairReconciliation, resultErr error) {
	if published != intent.Predecessor && published != intent.Target {
		return 0, recoveryfault.Migration("identity_conflict", protocol.ErrBinding)
	}
	// Ignore only this exact bootstrap intent. Other transitions retain their
	// existing owners and cannot be overwritten by restart recovery. Only a
	// readable record is a deferral; a read fault is never a transition.
	for _, transitionPending := range []func(string) (bool, error){generationhistory.Pending, recoveryalias.Present} {
		pending, err := transitionPending(root)
		if err != nil {
			return 0, recoveryfault.Migration("state_unreadable", err)
		}
		if pending {
			return PublishedPairTransitionPending, nil
		}
	}
	if history, err := privatePairHistoryUnreferenced(ctx, root, intent.Predecessor, intent.Target); err != nil || history != PublishedPairReconciled {
		return history, err
	}
	identity, found, err := identityrecord.ReadDaemon(filepath.Join(root, privatepath.SupervisorDirectory))
	if err != nil || !found {
		return 0, recoveryfault.Migration("state_unreadable", prooferr.Classify(protocol.ErrBinding, err))
	}
	if !migrationrecord.MatchesBinding(identity, intent.Predecessor) && !migrationrecord.MatchesBinding(identity, intent.Target) {
		return 0, recoveryfault.Migration("identity_conflict", protocol.ErrBinding)
	}
	client, err := prepareExactPublishedPair(ctx, intent.Target, options)
	if err != nil {
		return 0, recoveryfault.Migration("predecessor_pair_unavailable", err)
	}
	defer func() {
		outcome, resultErr = settlePublishedPairReconciliation(outcome, resultErr, client.CloseAfterPending(resultErr))
	}()
	observation, err := client.availableForTransition(ctx, false)
	if err != nil {
		return 0, recoveryfault.Migration("observation_failed", err)
	}
	if !observation.ready() {
		return PublishedPairTransitionPending, nil
	}
	return reconciledOutcome(publishPrivateDaemonIdentityContext(ctx, filepath.Join(root, privatepath.SupervisorDirectory), client.Binding(), client.options.PrivateGenerationGuard))
}

// PrivateSupervisorPairMissing is the canonical missing-pair fact: a recorded
// executable of binding no longer exists. An unrecorded path is not checked,
// and any other stat failure is an error, never absence.
func PrivateSupervisorPairMissing(binding supervisorref.SupervisorRef) (bool, error) {
	missing := false
	for _, path := range []string{binding.ClientExecutable, binding.DaemonExecutable} {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			missing = true
		} else if err != nil {
			return false, err
		}
	}
	return missing, nil
}

// privatePairReconciliationAllowed returns PublishedPairReconciled when the
// repair may proceed and PublishedPairTransitionPending when a readable
// transition owns the generation.
func privatePairReconciliationAllowed(ctx context.Context, root string, published supervisorref.SupervisorRef) (PublishedPairReconciliation, error) {
	pending, err := PrivateRuntimeTransitionPending(root)
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	recovery, err := recoveryalias.Present(root)
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	if pending || recovery {
		return PublishedPairTransitionPending, nil
	}
	return privatePairHistoryUnreferenced(ctx, root, published)
}

func privatePairHistoryUnreferenced(ctx context.Context, root string, bindings ...supervisorref.SupervisorRef) (PublishedPairReconciliation, error) {
	history, _, err := migrationhistory.Read(filepath.Join(root, privatepath.SupervisorDirectory))
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	for _, edge := range history.Migrations {
		if err = ctx.Err(); err != nil {
			return 0, err
		}
		for _, binding := range bindings {
			if migrationrecord.MatchesBinding(edge.Legacy, binding) || migrationrecord.MatchesBinding(edge.Successor, binding) {
				return PublishedPairTransitionPending, nil
			}
		}
	}
	return PublishedPairReconciled, nil
}

func prepareExactPublishedPair(ctx context.Context, candidate supervisorref.SupervisorRef, options Options) (*Client, error) {
	options, err := optionsForPublishedPrivateBinding(candidate, options)
	if err != nil {
		return nil, err
	}
	if legacyref.SavedClient(candidate) {
		return prepareCurrentHistoricalPrivateTarget(ctx, candidate, options)
	}
	selected, err := installedpath.CanonicalRole("recorded_client", candidate.ClientExecutable)
	if err != nil || selected != candidate.ClientExecutable {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	daemon, err := installedpath.CanonicalRole("recorded_daemon", candidate.DaemonExecutable)
	if err != nil || daemon != candidate.DaemonExecutable {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	options.RuntimeClientExecutable = selected
	client, err := NewClient(candidate, options)
	if err != nil {
		return nil, err
	}
	if err = verifyPublishedPrivatePair(ctx, client, candidate); err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	qualifyPrivateClientConstruction(client)
	return client, nil
}

func replaceReconciledPrivateBinding(root string, before, candidate supervisorref.SupervisorRef) error {
	data, err := controlrecord.MarshalCanonical(identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: candidate})
	if err != nil {
		return err
	}
	writeErr := replacePrivateSupervisorBindingRecord(root, data)
	// A rename can commit before its directory barrier reports failure. Read
	// through the canonical store while still exclusive before advancing.
	winner, found, readErr := bindingrecord.Read(root)
	if readErr != nil {
		return recoveryfault.Migration("state_unreadable", errors.Join(writeErr, readErr))
	}
	if found && winner == candidate {
		return recordfile.Acknowledge(filepath.Join(root, privatepath.SupervisorDirectory))
	}
	if found && winner == before {
		return recoveryfault.Migration("observation_failed", prooferr.Classify(protocol.ErrBinding, writeErr))
	}
	return recoveryfault.Migration("identity_conflict", prooferr.Classify(protocol.ErrBinding, writeErr))
}

// PublishVerifiedPrivatePredecessorWithLock adopts an inspection's recorded
// predecessor only when its daemon provenance agrees. It never substitutes a
// prepared successor. Missing provenance retains the original bootstrap path.
func PublishVerifiedPrivatePredecessorWithLock(ctx context.Context, root string, predecessor supervisorref.SupervisorRef) error {
	return PublishVerifiedPrivatePredecessorWithOptionsAndLock(ctx, root, predecessor, Options{})
}

// PublishVerifiedPrivatePredecessorWithOptionsAndLock uses resident publication
// authority only if adoption must create a missing logical binding.
func PublishVerifiedPrivatePredecessorWithOptionsAndLock(ctx context.Context, root string, predecessor supervisorref.SupervisorRef, options Options) error {
	if _, found, err := bindingrecord.Read(root); err != nil {
		return err
	} else if found {
		return publishPrivateSupervisorBindingIfAbsentContext(ctx, root, predecessor, options.PrivateGenerationGuard)
	}
	identity, found, err := identityrecord.ReadDaemon(filepath.Join(root, privatepath.SupervisorDirectory))
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if !migrationrecord.MatchesBinding(identity, predecessor) {
		return recoveryfault.Migration("identity_conflict", fmt.Errorf("%w: inspection predecessor does not match daemon provenance", protocol.ErrBinding))
	}
	return publishPrivateSupervisorBindingIfAbsentContext(ctx, root, predecessor, options.PrivateGenerationGuard)
}

// PublishVerifiedPrivatePredecessorWithLock uses the authority that constructed
// this client. Existing equivalent predecessors remain observational reads.
func (c *Client) PublishVerifiedPrivatePredecessorWithLock(ctx context.Context, root string, predecessor supervisorref.SupervisorRef) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	return PublishVerifiedPrivatePredecessorWithOptionsAndLock(ctx, root, predecessor, c.options)
}

// A historical copied target can only be reused as the exact already-current
// complete generation. Installed transport supplies the actual protocol proof;
// this branch never grants a start or reconstructs historical client fields.
func prepareCurrentHistoricalPrivateTarget(ctx context.Context, target supervisorref.SupervisorRef, options Options) (*Client, error) {
	root := filepath.Dir(filepath.Dir(target.ConfigPath))
	published, found, err := bindingrecord.Read(root)
	if err != nil {
		return nil, err
	}
	if !found || published != target {
		return nil, ErrHistoricalTargetUnsupported
	}
	complete, err := generationhistory.Complete(root, target)
	if err != nil {
		return nil, err
	}
	if !complete {
		return nil, ErrHistoricalTargetUnsupported
	}
	selected, err := recoveryselection.Client(target, options.RuntimeClientExecutable)
	if err != nil {
		return nil, err
	}
	options.RuntimeClientExecutable = selected
	client, err := NewClient(target, options)
	if err != nil {
		return nil, err
	}
	daemon, err := recoveryselection.Daemon(target, filepath.Join(filepath.Dir(selected), "pueued"))
	if err == nil {
		err = attachPrivateDaemon(client, daemon)
	}
	if err == nil {
		err = client.Ready(ctx)
	}
	if err != nil {
		return nil, prooferr.Classify(ErrHistoricalTargetNotReady, err, client.CloseAfterPending(err))
	}
	return client, nil
}
