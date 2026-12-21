package pueue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/versionprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// PrivateRecovery is the result of one private recovery attempt. It holds
// either the recovered client or the verified fact that the completed
// published pair is missing and no compatible pair answers. The fact names no
// action; the supervisor owns the decision to reconcile.
type PrivateRecovery struct {
	client          *Client
	cause           error
	pairUnavailable bool
}

// Client returns the recovered client, or nil when the pair is unavailable.
func (r PrivateRecovery) Client() *Client { return r.client }

// PairUnavailable reports the verified missing-pair fact.
func (r PrivateRecovery) PairUnavailable() bool { return r.pairUnavailable }

// Cause returns the diagnostic error behind PairUnavailable, or nil.
func (r PrivateRecovery) Cause() error { return r.cause }

// AttemptPrivateRecovery reopens a saved private task through the state-rooted
// supervisor. It first adopts a live, completed successor proven to own the
// saved generation; a stopped endpoint is restarted only from that exact
// completed publication. A genuinely legacy root may restart only the exact
// saved pair when its daemon identity proves the same generation. The durable
// task binding remains unchanged while the runtime binding names the active
// generation actually used for control. Every operational fault is returned
// as the error, never as PairUnavailable.
func AttemptPrivateRecovery(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (PrivateRecovery, error) {
	bootstrapContext, cancel, probe, err := prepareSavedPrivateProbe(ctx, stateRoot, saved, clientExecutable, daemonExecutable, options)
	if err != nil {
		return PrivateRecovery{}, err
	}
	defer cancel()
	if probe.client != nil {
		return PrivateRecovery{client: probe.client}, nil
	}
	options = probe.options
	var recovery PrivateRecovery
	if err = WithBootstrapLockContext(bootstrapContext, stateRoot, func(lockedContext context.Context) error {
		if validationErr := validateSavedPrivateConfig(lockedContext, stateRoot, saved, options); validationErr != nil {
			return validationErr
		}
		// A pending explicit repair may have preserved the old config under a
		// root-owned alias. Reopen that exact endpoint first so its queued work
		// remains recoverable; this is the only recovery exception to the
		// current state-root config.
		recovered, _, found, recoveryErr := recoverPrivateRecoveryBinding(lockedContext, stateRoot, saved, clientExecutable, daemonExecutable, options)
		if recoveryErr != nil || found {
			recovery = PrivateRecovery{client: recovered}
			return recoveryErr
		}
		recovery, recoveryErr = recoverPrivateGenerationWithLock(lockedContext, stateRoot, saved, clientExecutable, daemonExecutable, options)
		return recoveryErr
	}); err != nil {
		return PrivateRecovery{}, errors.Join(err, recovery.client.CloseAfterPending(err))
	}
	return recovery, nil
}

func validateSavedPrivateConfig(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options) error {
	resolution, err := privateResolution(options)
	if err != nil {
		return err
	}
	_, _, err = privateBindingConfig(ctx, stateRoot, filepath.Join(stateRoot, privatepath.SupervisorDirectory), resolution, &saved, options)
	return err
}

func probeSavedPrivate(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (*Client, error) {
	probed, ready, _, err := observePrivateWithGate(ctx, clientExecutable, daemonExecutable, stateRoot, options, privateProbeSnapshot, generationphase.Observable, func(checkContext context.Context, client *Client, _ queuestatus.QueueSnapshot) (bool, error) {
		current, found, resolveErr := generationhistory.ResolveWithLock(checkContext, stateRoot, saved)
		if resolveErr != nil {
			return false, resolveErr
		}
		return found && generationref.Matches(client.Binding(), current), nil
	})
	return finishSavedPrivateProbe(saved, probed, ready, err)
}

func finishSavedPrivateProbe(saved supervisorref.SupervisorRef, probed *Client, ready bool, err error) (*Client, error) {
	if err != nil {
		return nil, versionprobe.BindingError(err)
	}
	if ready {
		probed.binding = saved
		return probed, nil
	}
	// An absent or refused endpoint is not ready. Exclusive recovery
	// re-observes it before its canonical closure; a close fault still fails.
	if probed != nil {
		return nil, probed.Close()
	}
	return nil, nil
}

func recoverPrivateGenerationWithLock(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (PrivateRecovery, error) {
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil {
		return PrivateRecovery{}, migration.StepFailure("read completed private supervisor generation", err)
	}
	if !found {
		client, legacyErr := recoverLegacyPrivateGeneration(ctx, stateRoot, saved, options)
		return PrivateRecovery{client: client}, legacyErr
	}

	current, connected, err := generationhistory.ResolveWithLock(ctx, stateRoot, saved)
	if err != nil {
		return PrivateRecovery{}, err
	}
	if !connected || !generationref.Matches(current, published) {
		return PrivateRecovery{}, fmt.Errorf("%w: saved private supervisor is unrelated to the completed active generation", protocol.ErrPrivateSupervisorMigrationRequired)
	}

	client, prepared, pairErr, prepareErr := preparePublishedPrivate(ctx, stateRoot, options)
	if prepareErr == nil && prepared && pairErr == nil {
		if err = client.StartPrivate(ctx, stateRoot); err != nil {
			return PrivateRecovery{}, errors.Join(err, client.CloseAfterPending(err))
		}
		client.binding = saved
		return PrivateRecovery{client: client}, nil
	}
	return recoverUnpreparedPublishedPrivate(ctx, unpreparedPublishedPrivate{
		stateRoot:        stateRoot,
		saved:            saved,
		published:        published,
		clientExecutable: clientExecutable,
		daemonExecutable: daemonExecutable,
		options:          options,
		prepared:         prepared,
		pairErr:          pairErr,
		prepareErr:       prepareErr,
	})
}

// unpreparedPublishedPrivate is the completed generation whose published pair
// could not be prepared for a clean start, with the preparation outcome.
type unpreparedPublishedPrivate struct {
	stateRoot        string
	saved            supervisorref.SupervisorRef
	published        supervisorref.SupervisorRef
	clientExecutable string
	daemonExecutable string
	options          Options
	prepared         bool
	pairErr          error
	prepareErr       error
}

func recoverUnpreparedPublishedPrivate(ctx context.Context, attempt unpreparedPublishedPrivate) (PrivateRecovery, error) {
	diagnostic := errors.Join(attempt.prepareErr, privatePublishedRecoveryError(attempt.pairErr))
	if complete, completeErr := generationfacts.Complete(attempt.stateRoot, attempt.published, false); completeErr != nil {
		return PrivateRecovery{}, errors.Join(completeErr, diagnostic)
	} else if !complete || (!attempt.prepared && attempt.prepareErr == nil) {
		// A failed proof says nothing about the transition; it is retried, so
		// Classify returns it without the migration-required class.
		return PrivateRecovery{}, prooferr.Classify(
			fmt.Errorf("%w: completed private supervisor transition changed during recovery", protocol.ErrPrivateSupervisorMigrationRequired),
			diagnostic,
		)
	}
	// A completed migration is not permission to discard a preparation or
	// close fault; only a verification failure of the published pair may be
	// inspected through a compatible pair.
	if attempt.prepareErr != nil {
		return PrivateRecovery{}, diagnostic
	}
	missing, err := PrivateSupervisorPairMissing(attempt.published)
	if err != nil {
		return PrivateRecovery{}, errors.Join(diagnostic, err)
	}
	// A compatible pair can still inspect the live endpoint of the completed
	// generation, but it is never allowed to start a stopped generation or
	// publish its own identity. Its own fault is the operational result.
	compatible, ready, probeErr := probePrivateCompatiblePair(ctx, attempt.saved, attempt.published, attempt.clientExecutable, attempt.daemonExecutable, attempt.options)
	if probeErr != nil {
		return PrivateRecovery{}, probeErr
	}
	if ready {
		return PrivateRecovery{client: compatible}, nil
	}
	// An unproven pair is no unavailable pair; the proof is retried.
	if errors.Is(diagnostic, prooferr.ErrUncertainDurability) {
		return PrivateRecovery{}, diagnostic
	}
	cause := prooferr.Classify(
		fmt.Errorf("%w: completed private supervisor pair is unavailable for restart", protocol.ErrPrivateSupervisorMigrationRequired),
		diagnostic,
	)
	if !missing {
		// A present pair that fails verification is not the missing-pair fact.
		return PrivateRecovery{}, cause
	}
	return PrivateRecovery{pairUnavailable: true, cause: cause}, nil
}

func recoverLegacyPrivateGeneration(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options) (*Client, error) {
	if pending, err := PrivateRuntimeTransitionPending(stateRoot); err != nil {
		return nil, err
	} else if pending {
		return nil, fmt.Errorf("%w: private supervisor transition must be completed before legacy recovery", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	identity, found, err := identityrecord.ReadDaemon(base)
	if err != nil {
		return nil, migration.StepFailure("read legacy private supervisor identity", err)
	}
	if !found || saved.DaemonExecutable == "" || !migration.MatchesBinding(identity, saved) {
		return nil, fmt.Errorf("%w: legacy private supervisor generation cannot be proven from saved identity", protocol.ErrPrivateSupervisorMigrationRequired)
	}

	client, err := BindSaved(ctx, saved, options)
	if err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	observation, err := client.availableForTransition(ctx, false)
	if err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	if !observation.ready() {
		if launchErr := client.validatePrivateGenerationLaunch(stateRoot); launchErr != nil {
			return nil, errors.Join(launchErr, client.CloseAfterPending(launchErr))
		}
		// The restart follows from the legacy identity read above.
		if err = recordfile.Acknowledge(base); err != nil {
			return nil, errors.Join(err, client.CloseAfterPending(err))
		}
		if err = client.closeRefusedPrivateEndpoint(ctx, observation); err == nil {
			err = client.startPrivate(ctx, stateRoot)
		}
		if err != nil {
			return nil, errors.Join(
				migration.StepFailure("restart exact legacy private supervisor", err),
				client.CloseAfterPending(err),
			)
		}
	}
	if err = client.EnsurePrivateSupervisorBindingWithLock(ctx, stateRoot); err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	client.binding = saved
	return client, nil
}

// PrivateRuntimeTransitionPending reports an unfinished private supervisor
// migration, bootstrap, upgrade drain, runtime restart or identity
// publication. Every record is read: any read failure is returned and
// outranks pending, so a pending record never masks an unreadable one. Writers
// of these records hold the root bootstrap EX, so a caller holding that lease
// observes a stable answer for the duration of its hold.
func PrivateRuntimeTransitionPending(stateRoot string) (bool, error) {
	migration, migrationErr := generationhistory.Pending(stateRoot)
	bootstrap, bootstrapErr := PrivateBootstrapPending(stateRoot)
	_, publication, publicationErr := identityrecord.ReadPublication(stateRoot)
	if err := errors.Join(migrationErr, bootstrapErr, publicationErr); err != nil {
		return false, err
	}
	return migration || bootstrap || publication, nil
}

// RecoverSaved binds a legacy supervisor and, when its endpoint is absent,
// starts the exact recorded daemon pair long enough to inspect and migrate its
// queue. The returned bool is true only when this call started that daemon;
// callers may shut down only that recovery-owned endpoint.
func RecoverSaved(ctx context.Context, operationRoot string, saved supervisorref.SupervisorRef, options Options) (*Client, bool, error) {
	return RecoverSavedWithPair(ctx, operationRoot, saved, "", "", options)
}

// RecoverSavedWithPair is the migration form of RecoverSaved. It uses the
// saved client and daemon while those installation paths still exist, then
// falls back to a caller-supplied verified pair when an upgrade removed them.
// The durable binding remains the saved supervisor; the pair only supplies the
// executable implementation used to inspect or restart that same endpoint.
func RecoverSavedWithPair(ctx context.Context, operationRoot string, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (*Client, bool, error) {
	if err := generationref.ValidateSaved(saved); err != nil {
		return nil, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	_, private := supervisorroot.ForConfig(saved.ConfigPath)
	stateRoot := operationRoot
	if private && !supervisorroot.IsPrivateConfig(operationRoot, saved.ConfigPath) {
		return nil, false, protocol.ErrConfiguration
	}
	if private {
		if err := refusePendingPrivateUpgrade(operationRoot); err != nil {
			return nil, false, err
		}
	}
	if private {
		resolvedClient, resolveErr := recoveryselection.Client(saved, clientExecutable)
		if resolveErr != nil {
			return nil, false, resolveErr
		}
		resolvedDaemon, resolveErr := recoveryselection.Daemon(saved, daemonExecutable)
		if resolveErr != nil {
			return nil, false, resolveErr
		}
		if recovered, started, found, recoveryErr := recoverPrivateRecoveryBinding(ctx, stateRoot, saved, resolvedClient, resolvedDaemon, options); found || recoveryErr != nil {
			if recoveryErr != nil {
				return nil, false, recoveryErr
			}
			return recovered, started, nil
		}
		clientExecutable = resolvedClient
	}
	return recoverSavedWithSelectedPair(ctx, saved, clientExecutable, daemonExecutable, options, stateRoot, private)
}

func recoverSavedWithSelectedPair(ctx context.Context, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options, stateRoot string, private bool) (*Client, bool, error) {
	options, err := optionsForSavedBinding(saved, options)
	if err != nil {
		return nil, false, err
	}
	clientExecutable, err = recoveryselection.Client(saved, clientExecutable)
	if err != nil {
		return nil, false, err
	}
	client, err := bindSavedForMigrationWithClient(ctx, saved, clientExecutable, options)
	if err != nil {
		return nil, false, errors.Join(err, client.CloseAfterPending(err))
	}
	if private {
		// Keep the verified predecessor daemon identity on the recovered client
		// even when its endpoint is already reachable. Migration must prove that
		// the process it shuts down is the saved supervisor before waiting for
		// the endpoint and process to disappear.
		daemon, daemonErr := recoveryselection.Daemon(saved, daemonExecutable)
		if daemonErr != nil {
			return nil, false, errors.Join(daemonErr, client.Close())
		}
		client.runtimeBinding.DaemonExecutable = daemon
		client.runtimeBinding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
		client.runtimeBinding.ClientSHA256, client.runtimeBinding.DaemonSHA256 = "", ""
	}
	observation, err := client.observeSavedRecoveryEndpoint(ctx, private)
	if err != nil {
		return nil, false, errors.Join(err, client.CloseAfterPending(err))
	}
	if observation.ready() {
		return client, false, nil
	}

	if private {
		if launchErr := client.validatePrivateGenerationLaunch(stateRoot); launchErr != nil {
			return nil, false, errors.Join(launchErr, client.CloseAfterPending(launchErr))
		}
	}
	daemon, err := recoveryselection.Daemon(saved, daemonExecutable)
	if err != nil {
		return nil, false, failPrivateTransitionClient(client, observation, err)
	}
	client.runtimeBinding.DaemonExecutable = daemon
	client.runtimeBinding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	client.runtimeBinding.ClientSHA256, client.runtimeBinding.DaemonSHA256 = "", ""
	if err = client.closeRefusedPrivateEndpoint(ctx, observation); err != nil {
		return nil, false, errors.Join(err, client.CloseAfterPending(err))
	}
	if err = startDaemon(ctx, stateRoot, daemon, client.runtimeBinding.ConfigPath, filepath.Dir(client.runtimeBinding.ConfigPath), options); err != nil {
		return nil, false, errors.Join(err, client.Close())
	}
	if err = waitReady(ctx, client, options.ObservationTimeout); err != nil {
		// Readiness failure is inconclusive: no successful private liveness
		// observation has proved that the recovered endpoint is safe to stop. Keep it alive and
		// leave a durable private recovery alias for the next bootstrap.
		combinedErr := err
		if private {
			aliasErr := client.PersistPrivateRecoveryBindingContext(ctx, stateRoot)
			combinedErr = errors.Join(combinedErr, aliasErr)
		}
		return nil, true, errors.Join(combinedErr, client.CloseAfterPending(combinedErr))
	}
	return client, true, nil
}

func (c *Client) observeSavedRecoveryEndpoint(ctx context.Context, private bool) (PrivateEndpointObservation, error) {
	observation, err := c.availableForTransition(ctx, true)
	if err == nil && !private {
		// External supervisors keep their original refused-endpoint failure.
		err = observation.projectedError()
	}
	return observation, err
}

// StopRecovered gracefully stops a supervisor that the caller started through
// RecoverSaved and waits until its endpoint is unavailable. It exists so a
// migration that fails while inspecting a recovery-owned queue can release
// that temporary daemon without duplicating the shutdown protocol.
func (c *Client) StopRecovered(ctx context.Context, timeout time.Duration, prior ...error) error {
	return stopRecoveredSupervisor(ctx, c, timeout, prior...)
}

func bindSavedMigrationClient(ctx context.Context, saved supervisorref.SupervisorRef, current *Client) (*Client, error) {
	if current == nil {
		return nil, protocol.ErrConfiguration
	}
	runtimeBinding := current.Binding()
	if runtimeBinding.ConfigPath != saved.ConfigPath {
		return nil, protocol.ErrBinding
	}
	if supervisorref.SameSupervisorIdentity(runtimeBinding, saved) {
		current.binding = saved
		return current, nil
	}
	if runtimeBinding.Endpoint == saved.Endpoint {
		if err := validateSameEndpointMigrationConfig(current, saved); err != nil {
			return nil, err
		}
		current.binding = saved
		current.runtimeBinding = runtimeBinding
		return current, nil
	}
	return bindSavedEndpointMigration(ctx, saved, current)
}

func validateSameEndpointMigrationConfig(current *Client, saved supervisorref.SupervisorRef) error {
	stateRoot, private := supervisorroot.ForConfig(saved.ConfigPath)
	if !private {
		return nil
	}
	resolution, err := current.resolution()
	if err != nil {
		return err
	}
	data, err := recordfile.Read(saved.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return err
	}
	resolved, err := configpath.Resolve(config, resolution)
	if err != nil {
		return err
	}
	return migrationconfig.Validate(resolved, filepath.Join(stateRoot, privatepath.SupervisorDirectory), saved.Endpoint)
}

func bindSavedEndpointMigration(ctx context.Context, saved supervisorref.SupervisorRef, current *Client) (*Client, error) {
	stateRoot, private := supervisorroot.ForConfig(saved.ConfigPath)
	if !private {
		return nil, protocol.ErrBinding
	}
	data, err := recordfile.Read(saved.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return nil, err
	}
	resolution, err := current.resolution()
	if err != nil {
		return nil, err
	}
	resolved, err := configpath.Resolve(config, resolution)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err = migrationconfig.Validate(resolved, base, ""); err != nil {
		return nil, err
	}
	socketPath, err := migrationconfig.SocketPath(saved.Endpoint)
	if err != nil {
		return nil, err
	}
	if err = privatepath.Within(base, socketPath); err != nil {
		return nil, fmt.Errorf("%w: legacy private supervisor endpoint is outside its private directory", protocol.ErrBinding)
	}
	migrationData, err := protocolconfig.ConfigWithSocketPath(data, socketPath)
	if err != nil {
		return nil, err
	}
	migrationPath, cleanup, err := configrecord.StageMigration(base, migrationData)
	if err != nil {
		return nil, err
	}
	migration, err := Bind(ctx, current.runtimeBinding.ClientExecutable, migrationPath, current.options)
	if err != nil {
		if migration != nil {
			migration.cleanup = cleanup
			return nil, errors.Join(err, migration.CloseAfterPending(err))
		}
		return nil, errors.Join(err, retainCleanupUntil(cleanup, err))
	}
	if migration.Binding().Endpoint != saved.Endpoint {
		return nil, prooferr.Classify(protocol.ErrBinding, cleanup())
	}
	migration.binding = saved
	migration.cleanup = cleanup
	if constructionErr := recordPrivateClientConstruction(migration, stateRoot); constructionErr != nil {
		return nil, errors.Join(constructionErr, migration.CloseAfterPending(constructionErr))
	}
	return migration, nil
}

func retainCleanupUntil(cleanup func() error, err error) error {
	if cleanup == nil {
		return nil
	}
	pending := transport.PendingHandles(err)
	if len(pending) == 0 {
		return cleanup()
	}
	go func() {
		for _, handle := range pending {
			<-handle.Done()
		}
		if cleanupErr := cleanup(); cleanupErr != nil {
			reportRetained(pending, fmt.Errorf("delegation-layer: deferred private supervisor cleanup failed: %w", cleanupErr))
		}
	}()
	return nil
}

func stopRecoveredSupervisor(parent context.Context, client *Client, timeout time.Duration, prior ...error) error {
	if client == nil {
		return protocol.ErrConfiguration
	}
	if parent == nil {
		return context.Canceled
	}
	if timeout <= 0 {
		timeout = DefaultObservationTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), timeout)
	defer cancel()
	process, processPresent, processErr := client.privateDaemonProcessIdentity()
	if processErr != nil {
		return processErr
	}
	var cleanupErr error
	for _, pending := range transport.PendingHandles(errors.Join(prior...)) {
		_, err := transport.AwaitPending(ctx, pending)
		if transport.PendingFrom(err) != nil {
			return fmt.Errorf("wait for recovered supervisor probe: %w", err)
		}
		cleanupErr = errors.Join(cleanupErr, err)
	}
	if err := client.Shutdown(ctx); err != nil {
		return errors.Join(cleanupErr, fmt.Errorf("cleanup recovered supervisor: %w", err))
	}
	if processPresent {
		return errors.Join(cleanupErr, client.waitUnavailableWithProcess(ctx, process))
	}
	return errors.Join(cleanupErr, client.WaitUnavailable(ctx))
}
