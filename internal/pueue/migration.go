package pueue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// MigratePrivateSupervisorWithLock reconciles a changed private daemon launch
// identity while the caller holds the state-root bootstrap lock. It preserves
// the queue and config, refuses to stop active work, and only clears the
// durable legacy alias after the current daemon is ready and its identity has
// been published.
func (c *Client) MigratePrivateSupervisorWithLock(ctx context.Context, stateRoot string) (resultErr error) {
	if err := validatePrivateMigrationClient(c, stateRoot); err != nil {
		return err
	}
	if err := c.validatePrivateMigrationPurpose(ctx, stateRoot); err != nil {
		return err
	}
	base := filepath.Dir(c.binding.ConfigPath)
	identity, found, pending, err := migrationjournal.State(base)
	if err != nil {
		return migrationrecord.StepFailure("read private supervisor migration state", err)
	}
	persistedBinding, bindingFound, err := bindingrecord.Read(stateRoot)
	if err != nil {
		return migrationrecord.StepFailure("read private supervisor logical binding", err)
	}
	current := migrationrecord.ForBinding(c.runtimeBinding)
	if err = migrationrecord.CheckDaemonIdentity(current); err != nil {
		return migrationrecord.StepFailure("current private daemon identity is unavailable", err)
	}
	currentMigrationIdentity := migrationrecord.ForBinding(c.binding)
	if pending == nil && !found {
		return c.retryIncompletePrivateBootstrap(ctx, stateRoot)
	}
	if !bindingFound {
		persistedBinding, err = c.publishRecoveredMigrationBinding(ctx, stateRoot, base, identity, pending)
		if err != nil {
			return err
		}
		bindingFound = true
	} else {
		// Resumption and reconciliation start, stop, retire or publish from
		// the records read above; one barrier proves them first.
		if err = recordfile.Acknowledge(base); err != nil {
			return err
		}
	}
	if pending != nil {
		return c.resumePrivateMigration(ctx, stateRoot, base, persistedBinding, bindingFound, identity, found, current, currentMigrationIdentity, *pending)
	}
	return c.reconcilePrivateSupervisor(ctx, stateRoot, persistedBinding, identity, current, currentMigrationIdentity)
}

// publishRecoveredMigrationBinding recovers the missing logical binding from
// the records read by migration and publishes it. The binding is derived from
// those records, so one barrier proves them, and every record read here,
// before it becomes visible; a pending resumption relies on the same barrier.
func (c *Client) publishRecoveredMigrationBinding(ctx context.Context, stateRoot, base string, identity migrationrecord.DaemonIdentity, pending *migrationrecord.Record) (supervisorref.SupervisorRef, error) {
	binding, err := c.resolveMissingMigrationBinding(ctx, stateRoot, identity)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if pending != nil && !migrationrecord.PredecessorMatches(*pending, binding) {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: pending migration has a different logical predecessor binding", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if err = recordfile.Acknowledge(base); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if err = publishPrivateSupervisorBindingIfAbsentContext(ctx, stateRoot, binding, c.options.PrivateGenerationGuard); err != nil {
		return supervisorref.SupervisorRef{}, migrationrecord.StepFailure("persist recovered private supervisor binding", err)
	}
	return binding, nil
}

func (c *Client) validatePrivateMigrationPurpose(ctx context.Context, stateRoot string) error {
	bootstrap, _, bootstrapErr := bootstraprecord.Read(stateRoot)
	if bootstrapErr != nil {
		return bootstrapErr
	}
	if bootstrap.DrainV1 != nil {
		pin, err := controlpin.Read(ctx, stateRoot)
		if err != nil {
			return err
		}
		pending, found, err := migrationjournal.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
		if err != nil || !found {
			return prooferr.Classify(upgradestate.ErrPrivateUpgradePending, err)
		}
		if err = validatePrivateUpgradeMigration(ctx, pin, pending); err != nil {
			return err
		}
		if pending.UpgradeGeneration.Target != c.binding {
			return protocol.ErrBinding
		}
	} else if err := refusePendingPrivateRestart(stateRoot); err != nil {
		return err
	}
	if bootstrap.DrainV1 == nil {
		if _, err := recoverPrivateIdentityPublication(stateRoot); err != nil {
			return migrationrecord.StepFailure("recover private identity publication", err)
		}
	}
	return nil
}

func validatePrivateMigrationClient(c *Client, stateRoot string) error {
	if c == nil || !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return protocol.ErrConfiguration
	}
	return c.verifyBinding()
}

func (c *Client) retryIncompletePrivateBootstrap(ctx context.Context, stateRoot string) error {
	bootstrapPending, bootstrapErr := bootstraprecord.LegacyPending(stateRoot)
	if bootstrapErr != nil {
		return migrationrecord.StepFailure("read private bootstrap state", bootstrapErr)
	}
	if !bootstrapPending {
		return fmt.Errorf("%w: private supervisor identity is unavailable for retry", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	recovery, recoveryErr := recoveryalias.Present(stateRoot)
	if recoveryErr != nil {
		return migrationrecord.StepFailure("read private supervisor recovery state", recoveryErr)
	}
	if recovery {
		return fmt.Errorf("%w: private supervisor recovery predecessor is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if startErr := c.StartPrivate(ctx, stateRoot); startErr != nil {
		return migrationrecord.StepFailure("retry incomplete private supervisor bootstrap", startErr)
	}
	return nil
}

func (c *Client) resolveMissingMigrationBinding(ctx context.Context, stateRoot string, identity migrationrecord.DaemonIdentity) (supervisorref.SupervisorRef, error) {
	if recovery, found, err := recoveryalias.Read(stateRoot); err != nil {
		return supervisorref.SupervisorRef{}, migrationrecord.StepFailure("read private supervisor recovery binding", err)
	} else if found {
		if !migrationrecord.MatchesBinding(identity, recovery) {
			return supervisorref.SupervisorRef{}, fmt.Errorf("%w: persisted private supervisor recovery binding does not own the live daemon", protocol.ErrPrivateSupervisorMigrationRequired)
		}
		return recovery, nil
	}
	if !migrationrecord.LogicalIdentityPresent(identity) {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: private supervisor logical predecessor provenance is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, identity.ConfigPath) || identity.ConfigPath != c.binding.ConfigPath {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: private supervisor logical predecessor provenance is outside the active state root", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !migrationrecord.LogicalMatches(identity, c.binding) {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: persisted private supervisor logical identity differs from the current config", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	ready, readyErr := c.availableForBootstrap(ctx)
	if readyErr != nil || !ready {
		if errors.Is(readyErr, prooferr.ErrUncertainDurability) {
			return supervisorref.SupervisorRef{}, migrationrecord.StepFailure("private supervisor logical predecessor binding is unavailable", readyErr)
		}
		return supervisorref.SupervisorRef{}, prooferr.Classify(protocol.ErrPrivateSupervisorMigrationRequired, fmt.Errorf("private supervisor logical predecessor binding is unavailable: %w", prooferr.Classify(protocol.ErrBinding, readyErr)))
	}
	// The exact endpoint has answered a validated status request. The persisted
	// daemon identity also carries the prior logical generation, so a changed
	// config cannot be relabeled as the live predecessor.
	if migrationrecord.MatchesBinding(identity, c.binding) {
		return c.binding, nil
	}
	if identity.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 &&
		c.binding.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 && identity.SHA256 == "" {
		predecessor := c.binding
		predecessor.DaemonExecutable = identity.Executable
		return predecessor, nil
	}
	return supervisorref.SupervisorRef{}, fmt.Errorf("%w: complete canonical predecessor binding is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
}

func (c *Client) reconcilePrivateSupervisor(ctx context.Context, stateRoot string, persisted supervisorref.SupervisorRef, identity, current, currentBinding migrationrecord.DaemonIdentity) error {
	if !migrationrecord.MatchesBinding(identity, persisted) {
		return fmt.Errorf("%w: canonical predecessor does not match daemon identity", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	legacyBinding := persisted
	if migrationrecord.MatchesCurrent(identity, current, currentBinding) && supervisorref.SameSupervisorIdentity(persisted, c.binding) {
		if startErr := c.StartPrivate(ctx, stateRoot); startErr != nil {
			return migrationrecord.StepFailure("verify successor before clearing private supervisor recovery", startErr)
		}
		if clearErr := retirePrivateRecoveryBinding(ctx, stateRoot, c.Binding(), func(authorizeContext context.Context) error {
			return c.authorizePrivateMigrationQueue(authorizeContext, stateRoot, c)
		}, c.options.PrivateGenerationGuard); clearErr != nil {
			return migrationrecord.StepFailure("clear completed private supervisor recovery", clearErr)
		}
		return nil
	}
	return c.migratePrivateSupervisor(ctx, stateRoot, legacyBinding, migrationrecord.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migrationrecord.ForBinding(legacyBinding),
		Successor:     currentBinding,
	})
}

func (c *Client) resumePrivateMigration(ctx context.Context, stateRoot, base string, legacyBinding supervisorref.SupervisorRef, bindingFound bool, identity migrationrecord.DaemonIdentity, found bool, current migrationrecord.DaemonIdentity, currentBinding migrationrecord.DaemonIdentity, pending migrationrecord.Record) error {
	if pending.UpgradeGeneration.OperationID != "" && pending.UpgradeGeneration.Target != c.binding {
		return protocol.ErrBinding
	}
	if migrationrecord.Prepared(pending) {
		if !migrationrecord.MatchesCurrent(pending.Successor, current, currentBinding) {
			if !bindingFound || !found ||
				!migrationrecord.MatchesBinding(pending.Legacy, legacyBinding) || !migrationrecord.MatchesBinding(identity, legacyBinding) {
				return fmt.Errorf("%w: private migration cannot replace its accepted successor", protocol.ErrPrivateSupervisorMigrationRequired)
			}
			if err := c.validatePrivateGenerationLaunch(stateRoot); err != nil {
				return err
			}
			if err := guardPrivateGeneration(ctx, stateRoot, c.options.PrivateGenerationGuard, func() error {
				return replacePreparedPrivateMigrationSuccessor(base, pending, currentBinding)
			}); err != nil {
				return err
			}
			pending.Successor = currentBinding
		}
		return c.resumeValidatedPreparedPrivateMigration(ctx, stateRoot, base, legacyBinding, bindingFound, identity, found, current, currentBinding, pending)
	}
	stopped, err := c.provePrivateMigrationShutdown(ctx, base, legacyBinding, identity, found, pending)
	if err != nil {
		return err
	}
	if migrationrecord.MatchesCurrent(stopped.Successor, current, currentBinding) {
		return c.completePendingPrivateMigration(ctx, stateRoot, base, stopped)
	}
	// Ordinary migration completes the durable target before selecting another
	// installation.
	return c.finishRecordedPrivateSuccessor(ctx, stateRoot, base, legacyBinding, bindingFound, stopped)
}

// resumeValidatedPreparedPrivateMigration preserves the recorded target after
// selection.
func (c *Client) resumeValidatedPreparedPrivateMigration(ctx context.Context, stateRoot, base string, legacyBinding supervisorref.SupervisorRef, bindingFound bool, identity migrationrecord.DaemonIdentity, found bool, current, currentBinding migrationrecord.DaemonIdentity, pending migrationrecord.Record) error {
	if err := migrationrecord.ValidatePending(pending, legacyBinding, bindingFound, c.binding, current, currentBinding); err != nil {
		return err
	}
	if pending.UpgradeGeneration.OperationID == "" && found && bindingFound && migrationrecord.MatchesCurrent(identity, current, currentBinding) && supervisorref.SameSupervisorIdentity(legacyBinding, c.binding) {
		return c.completePendingPrivateMigration(ctx, stateRoot, base, pending)
	}
	if !found || !migrationrecord.MatchesBinding(pending.Legacy, legacyBinding) || !migrationrecord.MatchesBinding(identity, legacyBinding) {
		return fmt.Errorf("%w: private migration journal does not match the persisted daemon identity", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return c.migratePrivateSupervisor(ctx, stateRoot, legacyBinding, pending)
}

// provePrivateMigrationShutdown owns the canonical requested/dispatched/stopped
// phase proof. It never selects a successor or finalizes a migration.
func (c *Client) provePrivateMigrationShutdown(ctx context.Context, base string, legacyBinding supervisorref.SupervisorRef, identity migrationrecord.DaemonIdentity, found bool, pending migrationrecord.Record) (_ migrationrecord.Record, resultErr error) {
	if pending.LegacyStopped {
		return pending, nil
	}
	if !found || !migrationrecord.MatchesBinding(pending.Legacy, legacyBinding) || !migrationrecord.MatchesBinding(identity, legacyBinding) {
		return pending, fmt.Errorf("%w: shutdown journal does not match the persisted daemon identity", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if pending.LegacyShutdownDispatched {
		return observeDispatchedPrivateMigrationShutdown(ctx, base, legacyBinding, pending, c.options)
	}
	if !pending.LegacyShutdownRequested {
		return pending, fmt.Errorf("%w: predecessor shutdown has not been requested", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	legacy, err := privateMigrationPIDObserver(legacyBinding, c.options)
	if err != nil {
		return pending, err
	}
	process, err := migrationrecord.PredecessorProcess(pending)
	if err != nil {
		return pending, err
	}
	unavailable, err := legacy.privateProcessUnavailable(process)
	if err != nil {
		return pending, migrationrecord.StepFailure("inspect requested predecessor shutdown", err)
	}
	if !unavailable {
		legacy, err = bindRecordedPredecessorTransport(ctx, filepath.Dir(base), legacyBinding, c.options)
		if err != nil {
			return pending, err
		}
		defer func() { resultErr = errors.Join(resultErr, legacy.CloseAfterPending(resultErr)) }()
	}
	updated, _, err := dispatchPrivateMigrationShutdown(ctx, base, legacy, pending)
	return updated, err
}

func observeDispatchedPrivateMigrationShutdown(ctx context.Context, base string, legacyBinding supervisorref.SupervisorRef, pending migrationrecord.Record, options Options) (_ migrationrecord.Record, resultErr error) {
	if !pending.LegacyShutdownDispatched {
		return pending, fmt.Errorf("%w: private migration shutdown phase is not dispatched", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if pending.LegacyPID <= 0 {
		return pending, fmt.Errorf("%w: dispatched private migration journal lacks a predecessor PID", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if pending.LegacyStopped {
		return pending, nil
	}
	observer, err := privateMigrationPIDObserver(legacyBinding, options)
	if err != nil {
		return pending, err
	}
	process, err := migrationrecord.PredecessorProcess(pending)
	if err != nil {
		return pending, err
	}
	processUnavailable, err := observer.privateProcessUnavailable(process)
	if err != nil {
		return pending, migrationrecord.StepFailure("inspect dispatched predecessor shutdown", err)
	}
	// A clean acknowledgement can precede graceful daemon closure. Its retained
	// fact permits only closure observation, even while the endpoint stays ready.
	if !processUnavailable && !pending.LegacyShutdownAcknowledged {
		transport, constructionErr := bindRecordedPredecessorTransport(ctx, filepath.Dir(base), legacyBinding, options)
		if constructionErr != nil {
			return pending, constructionErr
		}
		defer func() { resultErr = errors.Join(resultErr, transport.CloseAfterPending(resultErr)) }()
		observation, reachErr := transport.availableForTransition(ctx, false)
		if reachErr != nil {
			return pending, dispatchedPredecessorObservationError(base, legacyBinding, pending, reachErr)
		}
		if observation.ready() {
			// Without retained acknowledgement, preserve conservative idempotent
			// request recovery. Bootstrap serialization outlives pending owners;
			// readiness alone does not establish whether shutdown was acknowledged.
			return retryUnacknowledgedPrivateMigrationShutdown(ctx, base, transport, pending, options.PrivateGenerationGuard)
		}
	}
	if err := observer.waitPrivateMigrationClosed(ctx, base, pending); err != nil {
		// The validated upgrade owner classifies its Wait result. Adding the
		// ordinary migration-required leaf would change that error authority.
		if pending.UpgradeGeneration.OperationID != "" {
			return pending, err
		}
		return pending, migrationrecord.StepFailure("wait for dispatched predecessor shutdown", err)
	}
	stopped := pending
	stopped.LegacyStopped = true
	if err := replacePrivateMigrationRecordContext(ctx, base, pending, stopped, options.PrivateGenerationGuard); err != nil {
		return pending, migrationrecord.StepFailure("record dispatched predecessor shutdown", err)
	}
	return stopped, nil
}

func retryUnacknowledgedPrivateMigrationShutdown(ctx context.Context, base string, transport *Client, pending migrationrecord.Record, guard PrivateGenerationGuard) (migrationrecord.Record, error) {
	retryable := pending
	retryable.LegacyShutdownDispatched = false
	if err := replacePrivateMigrationRecordContext(ctx, base, pending, retryable, guard); err != nil {
		return pending, migrationrecord.StepFailure("restore retryable predecessor shutdown", err)
	}
	stopped, _, retryErr := dispatchPrivateMigrationShutdown(ctx, base, transport, retryable)
	return stopped, retryErr
}

func (c *Client) waitPrivateMigrationClosed(ctx context.Context, base string, pending migrationrecord.Record) error {
	if pending.UpgradeGeneration.OperationID != "" {
		if err := c.requirePrivateUpgradePredecessorClosed(ctx, base, pending); err != nil {
			return err
		}
	}
	process, err := migrationrecord.PredecessorProcess(pending)
	if err != nil {
		return err
	}
	if err = c.waitUnavailableWithProcess(ctx, process); err != nil {
		return err
	}
	return nil
}

// privateMigrationPIDObserver authenticates only config for native waiting and
// stale-socket cleanup. It never selects, probes or executes a CLI.
func privateMigrationPIDObserver(binding supervisorref.SupervisorRef, options Options) (*Client, error) {
	options, err := optionsForSavedBinding(binding, options)
	if err != nil {
		return nil, err
	}
	runtime := binding
	alias, found, err := recoveryconfig.ReadAlias(filepath.Dir(filepath.Dir(binding.ConfigPath)))
	if err != nil {
		return nil, err
	}
	if found {
		if !alias.Matches(binding) {
			return nil, fmt.Errorf("%w: recovery alias differs from recorded predecessor", protocol.ErrBinding)
		}
		runtime.ConfigPath = alias.Record.ConfigPath
		runtime.ConfigDigest = alias.Record.ConfigSHA256
		runtime.ResolvedConfigSHA256 = alias.EffectiveSHA256
	}
	return &Client{binding: binding, runtimeBinding: runtime, options: options}, nil
}

func (c *Client) finishRecordedPrivateSuccessor(ctx context.Context, stateRoot, base string, persisted supervisorref.SupervisorRef, bindingFound bool, pending migrationrecord.Record) error {
	if !migrationrecord.LogicalIdentityPresent(pending.Successor) {
		return fmt.Errorf("%w: stopped migration lacks a logical successor binding", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !migrationrecord.MatchesBinding(pending.Successor, c.binding) {
		return fmt.Errorf("%w: complete canonical accepted successor is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if err := migrationrecord.ValidatePending(pending, persisted, bindingFound, c.binding, pending.Successor, pending.Successor); err != nil {
		return err
	}
	if err := c.verifyBinding(); err != nil {
		return migrationrecord.StepFailure("recorded successor configuration changed", err)
	}
	return c.completePendingPrivateMigration(ctx, stateRoot, base, pending)
}

func (c *Client) completePendingPrivateMigration(ctx context.Context, stateRoot, base string, pending migrationrecord.Record) error {
	if pending.UpgradeGeneration.OperationID != "" {
		return c.completePrivateUpgradeMigration(ctx, stateRoot, base, pending)
	}
	observation, err := c.availableForTransition(ctx, true)
	if err != nil {
		return migrationrecord.StepFailure("verify successor before clearing private supervisor recovery", err)
	}
	if !observation.ready() {
		// The caller has validated this journal's recorded successor; only that
		// exact client may close a refused endpoint and start.
		startErr := c.closeRefusedPrivateEndpoint(ctx, observation)
		if startErr == nil {
			startErr = c.startPrivate(ctx, stateRoot)
		}
		if startErr != nil {
			return migrationrecord.StepFailure("restart successor before clearing private supervisor recovery", startErr)
		}
	}
	if err := c.commitPrivateMigrationCompletion(ctx, stateRoot, base, pending); err != nil {
		return err
	}
	if clearErr := retirePrivateRecoveryBinding(ctx, stateRoot, c.Binding(), nil, c.options.PrivateGenerationGuard); clearErr != nil {
		return migrationrecord.StepFailure("clear completed private supervisor recovery", clearErr)
	}
	return nil
}

func (c *Client) migratePrivateSupervisor(ctx context.Context, stateRoot string, legacy supervisorref.SupervisorRef, migration migrationrecord.Record) (resultErr error) {
	if err := c.validatePrivateGenerationLaunch(stateRoot); err != nil {
		return err
	}
	historical := migration.UpgradeGeneration.OperationID == "" && legacy.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1
	var (
		oldSupervisor *Client
		recoveryOwned bool
		err           error
	)
	if historical {
		// Historical recovery's launch validator forbids Start. Reuse its
		// installed selection and alias replay before exposing fresh intent.
		oldSupervisor, recoveryOwned, err = RecoverSavedWithPair(ctx, stateRoot, legacy, c.runtimeBinding.ClientExecutable, c.runtimeBinding.DaemonExecutable, c.options)
		if err != nil {
			return migrationrecord.StepFailure("recover previous private supervisor", err)
		}
	}
	base := filepath.Dir(c.binding.ConfigPath)
	// Prepared intent selects the durable target; it grants no shutdown
	// authority. Queue authorization still precedes PID capture and every
	// shutdown flag, while readers may observe the exact live Legacy.
	if err = publishPrivateMigrationStateContext(ctx, base, migration, c.options.PrivateGenerationGuard); err != nil {
		prepareErr := migrationrecord.StepFailure("prepare private migration journal", err)
		return errors.Join(prepareErr, oldSupervisor.CloseAfterPending(prepareErr))
	}
	if !historical {
		oldSupervisor, recoveryOwned, err = c.openPreparedMigrationPredecessor(ctx, stateRoot, legacy, migration)
		if err != nil {
			return err
		}
	}
	shutdownOwned := false
	queueSafe := false
	defer func() {
		// A failed proof ends this attempt. Replaying the alias here could
		// consume the very journal the next lock owner must prove first.
		if resultErr != nil && !errors.Is(resultErr, prooferr.ErrUncertainDurability) {
			resultErr = prooferr.JoinOutcome(resultErr, oldSupervisor.PersistPrivateRecoveryBindingContext(ctx, stateRoot))
		}
		// Only a successful queue authorization grants stop authority.
		// Once the journal owns shutdown, it retains it through completion.
		if recoveryOwned && queueSafe && !shutdownOwned && !errors.Is(resultErr, prooferr.ErrUncertainDurability) {
			resultErr = prooferr.JoinOutcome(resultErr, oldSupervisor.StopRecovered(ctx, c.options.ObservationTimeout, resultErr))
		}
		resultErr = prooferr.JoinOutcome(resultErr, oldSupervisor.CloseAfterPending(resultErr))
	}()
	shutdownOwned, queueSafe, err = c.runPrivateMigration(ctx, stateRoot, base, oldSupervisor, &migration)
	return err
}

func (c *Client) openPreparedMigrationPredecessor(ctx context.Context, stateRoot string, legacy supervisorref.SupervisorRef, record migrationrecord.Record) (*Client, bool, error) {
	if record.UpgradeGeneration.OperationID == "" {
		return RecoverSavedWithPair(ctx, stateRoot, legacy, c.runtimeBinding.ClientExecutable, c.runtimeBinding.DaemonExecutable, c.options)
	}
	pin, err := controlpin.Read(ctx, stateRoot)
	if err != nil {
		return nil, false, err
	}
	drain, found, err := drainread.Read(pin, record.UpgradeGeneration.OperationID)
	if err != nil || !found {
		return nil, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	client, err := preparePrivateUpgradePredecessor(ctx, pin, drain, c.options)
	return client, false, err
}

func (c *Client) runPrivateMigration(ctx context.Context, stateRoot, base string, oldSupervisor *Client, migration *migrationrecord.Record) (shutdownOwned, queueSafe bool, resultErr error) {
	if migration == nil {
		return false, false, protocol.ErrConfiguration
	}
	if err := c.authorizePrivateMigrationQueue(ctx, stateRoot, oldSupervisor); err != nil {
		return false, false, err
	}
	queueSafe = true
	if err := oldSupervisor.PersistPrivateRecoveryBindingContext(ctx, stateRoot); err != nil {
		return false, queueSafe, migrationrecord.StepFailure("prepare private supervisor migration", err)
	}
	oldProcess, processPresent, err := oldSupervisor.privateDaemonProcessIdentity()
	if err != nil {
		return false, queueSafe, migrationrecord.StepFailure("capture previous private supervisor process identity", err)
	}
	if !processPresent {
		return false, queueSafe, fmt.Errorf("%w: previous private supervisor process identity is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	initial := *migration
	initial.LegacyPID = oldProcess.PID
	initial.LegacyProcessStart = oldProcess.StartToken
	initial.LegacyShutdownRequested = true
	if err = replacePrivateMigrationRecordContext(ctx, base, *migration, initial, c.options.PrivateGenerationGuard); err != nil {
		return false, queueSafe, migrationrecord.StepFailure("record previous private supervisor shutdown request", err)
	}
	*migration = initial
	// The journal now owns the shutdown request. A crash before Start may safely
	// retry the same idempotent control request against this exact process
	// incarnation; a successful Start is recorded separately before observation.
	shutdownOwned = true
	stopped, _, err := dispatchPrivateMigrationShutdown(ctx, base, oldSupervisor, *migration)
	*migration = stopped
	if err != nil {
		return shutdownOwned, queueSafe, err
	}
	return shutdownOwned, queueSafe, c.completePendingPrivateMigration(ctx, stateRoot, base, *migration)
}

func dispatchPrivateMigrationShutdown(ctx context.Context, base string, legacy *Client, pending migrationrecord.Record) (migrationrecord.Record, bool, error) {
	if legacy == nil || !pending.LegacyShutdownRequested || pending.LegacyShutdownDispatched || pending.LegacyStopped {
		return pending, false, fmt.Errorf("%w: private migration shutdown request is invalid", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	process, err := migrationrecord.PredecessorProcess(pending)
	if err != nil {
		return pending, false, err
	}
	processUnavailable, err := legacy.privateProcessUnavailable(process)
	if err != nil {
		return pending, false, migrationrecord.StepFailure("inspect requested predecessor shutdown", err)
	}
	if !processUnavailable {
		var dispatched bool
		pending, dispatched, err = requestPrivateMigrationShutdown(ctx, base, legacy, pending)
		if err != nil {
			return pending, dispatched, err
		}
	}
	if err := legacy.waitPrivateMigrationClosed(ctx, base, pending); err != nil {
		if pending.UpgradeGeneration.OperationID != "" {
			return pending, pending.LegacyShutdownDispatched, err
		}
		return pending, pending.LegacyShutdownDispatched, migrationrecord.StepFailure("wait for previous private supervisor", err)
	}
	stopped := pending
	stopped.LegacyStopped = true
	if err := replacePrivateMigrationRecordContext(ctx, base, pending, stopped, legacy.options.PrivateGenerationGuard); err != nil {
		return pending, pending.LegacyShutdownDispatched, migrationrecord.StepFailure("record previous private supervisor shutdown", err)
	}
	return stopped, stopped.LegacyShutdownDispatched, nil
}

func requestPrivateMigrationShutdown(ctx context.Context, base string, legacy *Client, pending migrationrecord.Record) (migrationrecord.Record, bool, error) {
	dispatched, shutdownErr := legacy.ShutdownDispatched(ctx)
	if dispatched {
		updated, err := recordPrivateMigrationShutdownDispatched(ctx, base, pending, shutdownErr == nil, legacy.options.PrivateGenerationGuard)
		if err != nil {
			return pending, true, err
		}
		pending = updated
	}
	if shutdownErr != nil {
		return restoreRetryablePrivateMigrationShutdown(ctx, base, pending, dispatched, shutdownErr, legacy.options.PrivateGenerationGuard)
	}
	if !dispatched {
		return pending, false, fmt.Errorf("%w: previous private supervisor shutdown was not dispatched", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return pending, true, nil
}

func recordPrivateMigrationShutdownDispatched(ctx context.Context, base string, pending migrationrecord.Record, acknowledged bool, guard PrivateGenerationGuard) (migrationrecord.Record, error) {
	updated := pending
	updated.LegacyShutdownDispatched = true
	updated.LegacyShutdownAcknowledged = acknowledged
	if err := replacePrivateMigrationRecordContext(ctx, base, pending, updated, guard); err != nil {
		return pending, migrationrecord.StepFailure("record dispatched predecessor shutdown", err)
	}
	return updated, nil
}

func restoreRetryablePrivateMigrationShutdown(ctx context.Context, base string, pending migrationrecord.Record, dispatched bool, shutdownErr error, guard PrivateGenerationGuard) (migrationrecord.Record, bool, error) {
	if !dispatched || transport.PendingFrom(shutdownErr) != nil {
		return pending, dispatched, migrationrecord.StepFailure("stop previous private supervisor", shutdownErr)
	}
	retryable := pending
	retryable.LegacyShutdownDispatched = false
	if err := replacePrivateMigrationRecordContext(ctx, base, pending, retryable, guard); err != nil {
		return pending, true, errors.Join(
			migrationrecord.StepFailure("restore retryable predecessor shutdown", err),
			shutdownErr,
		)
	}
	return retryable, true, migrationrecord.StepFailure("stop previous private supervisor", shutdownErr)
}

func (c *Client) authorizePrivateMigrationQueue(ctx context.Context, stateRoot string, oldSupervisor *Client) error {
	if c == nil || oldSupervisor == nil {
		return protocol.ErrConfiguration
	}
	if c.options.PrivateMigrationAuthorizer == nil {
		return fmt.Errorf("%w: private migration policy is not configured", ErrMigrationAuthorization)
	}
	snapshot, err := oldSupervisor.Snapshot(ctx)
	if err != nil {
		return migrationrecord.StepFailure("inspect previous private supervisor", err)
	}
	authorizerReached, err := c.authorizePrivateMigrationJobs(ctx, stateRoot, oldSupervisor.Binding(), snapshot.Jobs)
	if authorizerReached && prooferr.DecisionIs(err, ErrPrivateSupervisorMigrationBusy) {
		if preserveErr := oldSupervisor.PersistPrivateRecoveryBindingContext(ctx, stateRoot); preserveErr != nil {
			return prooferr.JoinOutcome(err,
				migrationrecord.StepFailure("preserve previous private supervisor", preserveErr))
		}
	}
	return prooferr.JoinOutcome(err)
}

// The live queue remains mutation authority. The offline callback preflight
// shares only these hooks, without the live wrapper's Busy-alias side effect.
func (c *Client) authorizePrivateMigrationJobs(ctx context.Context, stateRoot string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (authorizerReached bool, err error) {
	if c.options.PrivateMigrationAuthorizer == nil {
		return false, fmt.Errorf("%w: private migration policy is not configured", ErrMigrationAuthorization)
	}
	if c.options.PrivateTerminalEvidencePreparer != nil {
		if err = c.options.PrivateTerminalEvidencePreparer(ctx, stateRoot, binding, append([]queuestatus.Job(nil), jobs...)); err != nil {
			return false, err
		}
	}
	return true, c.options.PrivateMigrationAuthorizer(ctx, stateRoot, binding, append([]queuestatus.Job(nil), jobs...))
}

func (c *Client) commitPrivateMigrationCompletion(ctx context.Context, root, base string, pending migrationrecord.Record) error {
	if pending.UpgradeGeneration.OperationID != "" {
		return commitPrivateUpgradeCompletion(ctx, root, pending, c.options)
	}
	completed, err := migrationhistory.CompletionRecorded(root, base, c.Binding(), pending)
	if err != nil {
		return err
	}
	if completed {
		// Completed history plus the exact published successor already owns
		// this fact. Only compare-and-remove cleanup remains after a crash,
		// which may also have preceded that history's directory barrier.
		if err = recordfile.Acknowledge(base); err != nil {
			return err
		}
		return clearPrivateMigrationRecord(base, pending)
	}
	return guardPrivateGeneration(ctx, root, c.options.PrivateGenerationGuard, func() error {
		if err := commitPrivateDaemonIdentity(base, c.Binding()); err != nil {
			return migrationrecord.StepFailure("publish successor before clearing private supervisor recovery", err)
		}
		if err := appendPrivateMigrationHistory(base, pending); err != nil {
			return migrationrecord.StepFailure("record completed private supervisor migration", err)
		}
		if err := clearPrivateMigrationRecord(base, pending); err != nil {
			return migrationrecord.StepFailure("clear completed private migration journal", err)
		}
		return nil
	})
}

// Only this exact predecessor endpoint observation may acquire progress meaning.
// The persisted migration subject is re-read; a pending sibling never lends its
// authority to cancellation, target, storage, identity or cleanup failures.
func dispatchedPredecessorObservationError(base string, predecessor supervisorref.SupervisorRef, pending migrationrecord.Record, cause error) error {
	ordinary := migrationrecord.StepFailure("inspect dispatched predecessor endpoint", cause)
	if pending.UpgradeGeneration.OperationID == "" || !pending.LegacyShutdownDispatched || pending.LegacyStopped || pending.UpgradeGeneration.Predecessor != predecessor || !prooferr.AllErrorCauses(cause, func(err error) bool { return errors.Is(err, protocol.ErrUnknown) }) {
		return ordinary
	}
	recorded, found, err := migrationjournal.Read(base)
	if err != nil {
		return errors.Join(ordinary, err)
	}
	if !found || recorded != pending {
		return prooferr.Classify(protocol.ErrBinding, ordinary)
	}
	return upgradestate.Pending("handoff_in_progress", cause)
}
