package pueue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/savedresolution"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StartPrivate starts the private daemon only when the bound endpoint is not
// already serving. It is intended for callers that prepared a client before
// migration and now hold the bootstrap lock.
func (c *Client) StartPrivate(ctx context.Context, stateRoot string) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return protocol.ErrConfiguration
	}
	if err := refusePendingPrivateRestart(stateRoot); err != nil {
		return err
	}
	if _, err := recoverPrivateIdentityPublication(stateRoot); err != nil {
		return err
	}
	observation, err := c.availableForTransition(ctx, true)
	if err != nil {
		return err
	}
	ready := observation.ready()
	if err := bindingrecord.Verify(stateRoot, c.binding, ready); err != nil {
		return errors.Join(err, observation.projectedError())
	}
	if ready {
		_, daemonFound, identityErr := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
		if identityErr != nil {
			return identityErr
		}
		if !daemonFound {
			return publishPrivateDaemonIdentityContext(ctx, filepath.Dir(c.binding.ConfigPath), c.Binding(), c.options.PrivateGenerationGuard)
		}
		return clearPrivateBootstrapPending(stateRoot)
	}
	if err := c.closeRefusedPrivateEndpoint(ctx, observation); err != nil {
		return err
	}
	return c.startPrivate(ctx, stateRoot)
}

// PreparePrivateWithLock binds the current private supervisor without starting
// its daemon. The caller must hold WithBootstrapLock for stateRoot; this split
// keeps migration and replacement startup in one serialized transition.
func PreparePrivateWithLock(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (client *Client, resultErr error) {
	return preparePrivateWithLock(ctx, clientExecutable, daemonExecutable, stateRoot, options, false)
}

// PreparePrivateForMigrationWithLock binds the current private supervisor
// without probing its endpoint. Explicit migration uses this form because a
// changed config may point the successor at a new socket while the legacy
// daemon is still serving the old socket. The caller must hold
// WithBootstrapLock for stateRoot and must inspect the legacy endpoint before
// starting the successor.
func PreparePrivateForMigrationWithLock(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (client *Client, resultErr error) {
	client, err := preparePrivateWithLock(ctx, clientExecutable, daemonExecutable, stateRoot, options, true)
	if err != nil {
		return client, err
	}
	prepared, err := preparePrivateInstalledCallback(ctx, stateRoot, client)
	if err != nil {
		if prepared != nil && prepared != client {
			err = errors.Join(err, prepared.CloseAfterPending(err))
		}
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	if prepared != client {
		if closeErr := client.Close(); closeErr != nil {
			return nil, errors.Join(closeErr, prepared.Close())
		}
	}
	return prepared, nil
}

// PreparePublishedPrivateWithLock reopens the exact completed generation
// recorded for stateRoot while the caller holds WithBootstrapLock. It first
// completes an interrupted readiness-gated identity publication, then verifies
// the published client, daemon, config, and resolver provenance without
// consulting staged successor inventory. The bool reports whether a published
// generation exists.
func PreparePublishedPrivateWithLock(ctx context.Context, stateRoot string, options Options) (*Client, bool, error) {
	client, found, pairErr, err := preparePublishedPrivate(ctx, stateRoot, options)
	if err != nil {
		return nil, found, err
	}
	if pairErr != nil {
		return nil, true, privatePublishedRecoveryError(pairErr)
	}
	return client, found, nil
}

// preparePublishedPrivate separates the exact published pair's verification
// failure (pairErr) from every other preparation or close fault (err), so a
// recovery owner can test the canonical missing-pair fact without discarding
// an operational fault.
func preparePublishedPrivate(ctx context.Context, stateRoot string, options Options) (client *Client, found bool, pairErr, resultErr error) {
	head, err := readPublishedPrivateHead(stateRoot)
	if err != nil || !head.found {
		return nil, head.found, nil, err
	}
	if !head.complete {
		if head.replayed {
			return nil, true, nil, privateTransitionPostconditionError()
		}
		return nil, true, nil, ErrPrivateSupervisorTransitionIncomplete
	}
	client, pairErr, err = preparePublishedPrivatePair(ctx, head.published, options)
	return client, true, pairErr, err
}

// publishedPrivateHead is the completed-generation fact shared by preparation
// and availability observation: the replayed publication, the published
// binding, and whether every transition of that binding is complete.
type publishedPrivateHead struct {
	published      supervisorref.SupervisorRef
	found          bool
	replayed       bool
	complete       bool
	upgradePending bool
}

func readPublishedPrivateHead(stateRoot string) (publishedPrivateHead, error) {
	replayed, err := recoverPrivateIdentityPublication(stateRoot)
	if err != nil {
		return publishedPrivateHead{upgradePending: isOnlyPrivateUpgradePending(err)}, privatePublishedRecoveryError(err)
	}
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil || !found {
		return publishedPrivateHead{found: found}, err
	}
	complete, err := generationhistory.Complete(stateRoot, published)
	if err != nil {
		return publishedPrivateHead{upgradePending: isOnlyPrivateUpgradePending(err)}, privatePublishedRecoveryError(err)
	}
	return publishedPrivateHead{published: published, found: true, replayed: replayed, complete: complete}, nil
}

// preparePublishedPrivatePair opens and verifies the exact present published
// pair. A verification failure is pairErr; a close fault after it is err.
func preparePublishedPrivatePair(ctx context.Context, published supervisorref.SupervisorRef, options Options) (client *Client, pairErr, resultErr error) {
	client, err := openPublishedPrivatePair(published, options)
	if err != nil {
		if errors.Is(err, recoveryselection.ErrUnavailable) {
			missing, statErr := PrivateSupervisorPairMissing(published)
			if statErr != nil {
				return nil, nil, errors.Join(err, statErr)
			}
			if missing {
				return nil, err, nil
			}
		}
		return nil, nil, err
	}
	if err = verifyPublishedPrivatePair(ctx, client, published); err != nil {
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			return nil, nil, errors.Join(privatePublishedRecoveryError(err), closeErr)
		}
		return nil, err, nil
	}
	// This strict preparation may restart the generation. Retain the same
	// optional construction qualification as Bind for its later shutdown owner.
	qualifyPrivateClientConstruction(client)
	return client, nil, nil
}

func openPublishedPrivatePair(published supervisorref.SupervisorRef, options Options) (*Client, error) {
	options, err := optionsForPublishedPrivateBinding(published, options)
	if err != nil {
		return nil, privatePublishedRecoveryError(err)
	}
	selected, err := recoveryselection.Client(published, options.RuntimeClientExecutable)
	if err != nil {
		return nil, privatePublishedRecoveryError(err)
	}
	options.RuntimeClientExecutable = selected
	client, err := NewClient(published, options)
	if err != nil {
		return nil, privatePublishedRecoveryError(err)
	}
	return client, nil
}

// PublishedPairAvailability is the clean availability fact of the completed
// published pair. The zero value is no fact and is returned only with an
// error. A fact never authorizes a start, unlink, or publication; it selects
// the existing owner of that state.
type PublishedPairAvailability uint8

const (
	// PublishedPairReady is a complete generation whose present pair verified.
	PublishedPairReady PublishedPairAvailability = iota + 1
	// PublishedPairNotPublished is a root with no published generation.
	PublishedPairNotPublished
	// PublishedPairIncomplete is a published generation with an unfinished
	// transition, restart intent, or launch witness for another pair.
	PublishedPairIncomplete
	// PublishedPairMemberMissing is a complete generation with a recorded
	// executable that no longer exists.
	PublishedPairMemberMissing
	// PublishedPairConfigChanged is a complete, present generation whose
	// canonical config parsed and resolved with the pinned resolver, and whose
	// client and daemon both proved their exact published provenance, but
	// whose config-derived identity changed. Only explicit migration may own
	// it; every other caller refuses with its ProjectedError.
	PublishedPairConfigChanged
)

// ProjectedError is the strict refusal a fact carries for callers that do
// not own it: config drift projects to the exact error that strict published
// verification returns for it. Every other fact projects to nil.
func (availability PublishedPairAvailability) ProjectedError() error {
	if availability == PublishedPairConfigChanged {
		return privatePublishedRecoveryError(protocol.ErrBinding)
	}
	return nil
}

// settlePublishedPairAvailability applies the release of the observation's
// client. A close fault discards the fact; its projected refusal stays in the
// error beside the fault.
func settlePublishedPairAvailability(availability PublishedPairAvailability, closeErr error) (PublishedPairAvailability, error) {
	if closeErr == nil {
		return availability, nil
	}
	if projected := availability.ProjectedError(); projected != nil {
		return 0, errors.Join(projected, closeErr)
	}
	return 0, closeErr
}

func isOnlyPrivateUpgradePending(err error) bool {
	return !taskdir.CleanupFault(err) && prooferr.AllErrorCauses(err, func(leaf error) bool {
		return prooferr.ExactCause(leaf, upgradestate.ErrPrivateUpgradePending)
	})
}

// ObservePublishedPrivatePairWithLock observes the completed published pair
// while the caller holds WithBootstrapLock. Completeness is decided before
// presence: an incomplete generation, such as a launch witness that names a
// relocated pair, belongs to reconciliation even when the published pair is
// present. Only a complete, present pair is opened and verified, then closed.
// Every read, verification, pending, context, or close fault returns the zero
// fact with its error; config drift is a fact only when nothing faulted.
func ObservePublishedPrivatePairWithLock(ctx context.Context, stateRoot string, options Options) (PublishedPairAvailability, error) {
	head, err := readPublishedPrivateHead(stateRoot)
	if err != nil {
		if head.upgradePending {
			return 0, recoveryfault.Migration("transition_pending", err)
		}
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	restart, err := restartview.PairPending(stateRoot)
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	if restart {
		return PublishedPairIncomplete, nil
	}
	if !head.found {
		return PublishedPairNotPublished, nil
	}
	if !head.complete {
		return PublishedPairIncomplete, nil
	}
	missing, err := PrivateSupervisorPairMissing(head.published)
	if err != nil {
		return 0, recoveryfault.Migration("state_unreadable", err)
	}
	if missing {
		return PublishedPairMemberMissing, nil
	}
	client, err := openPublishedPrivatePair(head.published, options)
	if err != nil {
		return 0, err
	}
	availability, pairErr := observePublishedPrivatePair(ctx, client, head.published)
	if pairErr != nil {
		if closeErr := client.CloseAfterPending(pairErr); closeErr != nil {
			return 0, errors.Join(privatePublishedRecoveryError(pairErr), closeErr)
		}
		return 0, privatePublishedRecoveryError(pairErr)
	}
	return settlePublishedPairAvailability(availability, client.Close())
}

// observePublishedPrivatePair is the availability form of
// verifyPublishedPrivatePair. Config-only drift does not stop verification:
// the selected daemon must still be a canonical executable file. Drift is a
// fact only after both metadata checks and the context check succeed.
func observePublishedPrivatePair(ctx context.Context, client *Client, published supervisorref.SupervisorRef) (PublishedPairAvailability, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	comparison, err := client.compareBinding()
	if err != nil {
		return 0, err
	}
	if comparison == generationref.Changed {
		return 0, protocol.ErrBinding
	}
	daemon, err := recoveryselection.Daemon(published, filepath.Join(filepath.Dir(client.runtimeBinding.ClientExecutable), "pueued"))
	if err != nil {
		return 0, err
	}
	if err = attachPrivateDaemon(client, daemon); err != nil {
		return 0, err
	}
	if err = ctx.Err(); err != nil {
		return 0, err
	}

	if comparison == generationref.ConfigChanged {
		return PublishedPairConfigChanged, nil
	}
	return PublishedPairReady, nil
}

func optionsForPublishedPrivateBinding(published supervisorref.SupervisorRef, options Options) (Options, error) {
	resolution, present, err := pathcontext.FromBinding(published)
	if err != nil || !present {
		return options, err
	}
	options.Resolution = &resolution
	options.resolutionPinned = true
	if options.Environment == nil || len(options.Environment) > 0 {
		options.Environment = controlenv.ForResolution(options.Environment, resolution)
	}
	return options, nil
}

func verifyPublishedPrivatePair(ctx context.Context, client *Client, published supervisorref.SupervisorRef) error {
	if err := client.verify(ctx); err != nil {
		return err
	}
	daemon, err := recoveryselection.Daemon(published, filepath.Join(filepath.Dir(client.runtimeBinding.ClientExecutable), "pueued"))
	if err != nil {
		return err
	}
	if err = attachPrivateDaemon(client, daemon); err != nil {
		return err
	}
	if client.Binding() != published {
		return protocol.ErrBinding
	}
	return nil
}

// privatePublishedRecoveryError classifies a failure to recover the published
// pair as a migration requirement. A failed durability proof and an
// interruption say nothing about the pair, so they keep their own class.
func privatePublishedRecoveryError(err error) error {
	if err == nil || errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || prooferr.DecisionIs(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		return err
	}
	return prooferr.Classify(protocol.ErrPrivateSupervisorMigrationRequired, fmt.Errorf("published private supervisor pair cannot be recovered: %w", err))
}

func preparePrivateWithLock(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, migrationOnly bool) (client *Client, resultErr error) {
	if err := refusePendingPrivateUpgrade(stateRoot); err != nil {
		return nil, err
	}
	bootstrapContext, cancel, options, err := privateBootstrapOptions(ctx, options)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return nil, fmt.Errorf("%w: private supervisor root must be canonical and absolute", protocol.ErrConfiguration)
	}
	resolution, err := privateResolution(options)
	if err != nil {
		return nil, err
	}
	clientPath, err := installedpath.Canonical(clientExecutable)
	if err != nil {
		return nil, err
	}
	daemonPath, err := installedpath.Canonical(daemonExecutable)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err = provision.Base(base); err != nil {
		return nil, err
	}
	if _, err = recoverPrivateIdentityPublication(stateRoot); err != nil {
		return nil, err
	}
	if published, found, readErr := bindingrecord.Read(stateRoot); readErr != nil {
		return nil, readErr
	} else if found {
		options, err = optionsForPublishedPrivateBinding(published, options)
		if err != nil {
			return nil, err
		}
		resolution, err = privateResolution(options)
		if err != nil {
			return nil, err
		}
	}
	return preparePrivateClient(bootstrapContext, stateRoot, options, resolution, clientPath, daemonPath, base, migrationOnly, true)
}

// validatePrivateGenerationLaunch guards publication of a new private process.
// Live historical generations remain readable. A stopped historical generation
// cannot be started to inspect its queue before migration authorization.
func (c *Client) validatePrivateGenerationLaunch(stateRoot string) error {
	if c.binding.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
		return recoveryfault.Migration("historical_target_not_ready", ErrHistoricalTargetNotReady)
	}
	resolution, err := c.resolution()
	if err != nil {
		return err
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	resolved, err := configrecord.Read(c.runtimeBinding.ConfigPath, base, resolution)
	if err != nil {
		return err
	}
	if resolved.Daemon.Callback != nil && !terminalcallback.Matches(base, resolved.Daemon.Callback, c.binding) {
		return fmt.Errorf("%w: new generation requires an installed callback in its accepted config; run_supervisor_migrate after legacy work finishes", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return nil
}

func (c *Client) startPrivate(ctx context.Context, stateRoot string) error {
	return c.startPrivateForRuntime(ctx, stateRoot, nil)
}

func (c *Client) startPrivateForRuntime(ctx context.Context, stateRoot string, restart *privateRuntimeRestartStart) (resultErr error) {
	attempted := false
	defer func() {
		if restart == nil {
			return
		}
		if resultErr != nil && !attempted {
			// Only this live caller can prove the canonical Start callback was
			// never entered. Crash/reply ambiguity has no such rollback right.
			resultErr = errors.Join(resultErr, restart.releaseUnstarted(context.WithoutCancel(ctx), c))
		}
		resultErr = errors.Join(resultErr, ctx.Err())
	}()
	if err := c.preparePrivateDaemonStart(ctx, stateRoot); err != nil {
		return err
	}
	base := filepath.Dir(c.binding.ConfigPath)
	started, startErr := startDaemonWithAuthorization(ctx, stateRoot, c.runtimeBinding.DaemonExecutable, c.binding.ConfigPath, base, c.options, restart)
	attempted = started.attempted
	if restart != nil && started.done != nil {
		// A post-Start guard/registration fault cannot hide a launched child.
		// Record its immutable before-reap birth even when Start reports a fault.
		// Settlement borrows the still-live actual EX and current generation
		// guard, not the canceled observation deadline. It consumes only this
		// Start's immutable future; it cannot launch or escape this callback.
		startErr = errors.Join(startErr, restart.recordBirth(context.WithoutCancel(ctx), c, started))
	}
	if startErr != nil {
		return startErr
	}
	if restart != nil {
		if err := restart.waitReady(ctx, c); err != nil {
			return err
		}
		return c.completeRuntimeRestartReady(ctx, stateRoot, restart)
	}
	if err := waitReady(ctx, c, c.options.ObservationTimeout); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("private pueued did not become ready after migration: %w", err))
	}
	if err := publishPrivateDaemonIdentityContext(ctx, base, c.Binding(), c.options.PrivateGenerationGuard); err != nil {
		return err
	}
	return nil
}

// Shared canonical validation and absence boundary for ordinary and runtime
// startup. It does not launch, repair scheduling, or manufacture a resume scope.
func (c *Client) preparePrivateDaemonStart(ctx context.Context, stateRoot string) error {
	if err := c.validatePrivateGenerationLaunch(stateRoot); err != nil {
		return err
	}
	if err := c.verifyBinding(); err != nil {
		return err
	}
	if c.runtimeBinding.DaemonExecutable == "" {
		return protocol.ErrBinding
	}
	// A transport may observe an old generation, but must never launch a new
	// daemon and publish the old daemon's provenance as its witness.
	if c.runtimeBinding.DaemonExecutable != c.binding.DaemonExecutable {
		return recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrBinding)
	}
	private := supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath)
	if !private && c.binding.ConfigPath != recoverybinding.ConfigPath(stateRoot) {
		return protocol.ErrConfiguration
	}
	base := filepath.Dir(c.binding.ConfigPath)
	if private {
		_, identityFound, err := identityrecord.ReadDaemon(base)
		if err != nil {
			return err
		}
		if !identityFound {
			if err := guardPrivateGeneration(ctx, stateRoot, c.options.PrivateGenerationGuard, func() error {
				return markPrivateBootstrapPendingWithinCommit(ctx, stateRoot)
			}); err != nil {
				return err
			}
		}
	}
	return c.WaitUnavailable(ctx)
}

func optionsForSavedBinding(saved supervisorref.SupervisorRef, options Options) (Options, error) {
	resolution, environment, err := savedresolution.Select(saved, options.Resolution, options.Environment)
	if err != nil {
		return Options{}, err
	}
	if resolution != nil {
		options.Resolution, options.Environment = resolution, environment
		options.resolutionPinned = true
	}
	return options, nil
}

// bindPrivateTransitionClient returns the endpoint observation beside any
// operational error. On an observation the verified client stays open, so an
// exclusive caller can finish its binding checks before the canonical
// closure. Every operational failure closes the client and returns no client.
func bindPrivateTransitionClient(ctx context.Context, clientPath, daemonPath, configPath string, options Options, cleanupSuccessful bool) (*Client, PrivateEndpointObservation, error) {
	client, err := Bind(ctx, clientPath, configPath, options)
	if err != nil {
		return nil, PrivateEndpointObservation{}, errors.Join(err, client.CloseAfterPending(err))
	}
	if err = attachPrivateDaemon(client, daemonPath); err != nil {
		return nil, PrivateEndpointObservation{}, errors.Join(err, client.Close())
	}
	if root, private := supervisorroot.ForConfig(configPath); private {
		published, found, readErr := bindingrecord.Read(root)
		if readErr != nil {
			return nil, PrivateEndpointObservation{}, errors.Join(readErr, client.Close())
		}
		if found && supervisorref.SameSupervisorIdentity(published, client.runtimeBinding) {
			client.binding = published
		}
	}
	_, observation, err := privateClientObserveSnapshot(ctx, client, cleanupSuccessful)
	if err != nil {
		return nil, PrivateEndpointObservation{}, errors.Join(err, client.CloseAfterPending(err))
	}
	return client, observation, nil
}

func (c *Client) available(ctx context.Context) (bool, error) {
	return c.availableWithCleanup(ctx, false)
}

func (c *Client) availableForBootstrap(ctx context.Context) (bool, error) {
	return c.availableWithCleanup(ctx, true)
}

func (c *Client) availableWithCleanup(ctx context.Context, cleanupSuccessful bool) (bool, error) {
	_, ready, err := privateClientReadySnapshotWithCleanup(ctx, c, cleanupSuccessful)
	return ready, err
}

func (c *Client) cleanupStatusOverflow(ctx context.Context, err error, allowed, cleaned bool) (bool, error) {
	if !allowed || cleaned || !errors.Is(err, commandstatus.ErrStatusControlLimit) || !isPrivateClient(c) {
		return false, nil
	}
	if cleanErr := c.cleanSuccessfulTasks(ctx); cleanErr != nil {
		return false, cleanErr
	}
	return true, nil
}

func isPrivateClient(c *Client) bool {
	if c == nil {
		return false
	}
	_, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	return private
}

func (c *Client) endpointProbe(ctx context.Context) (unavailable, refused bool, resultErr error) {
	if c == nil || ctx == nil {
		return false, false, context.Canceled
	}
	path, err := endpointprobe.SocketPath(c.runtimeBinding.Endpoint)
	if err != nil {
		return false, false, err
	}
	return endpointprobe.Probe(ctx, path)
}

func privateClientReadyEndpoint(ctx context.Context, client *Client) (bool, error) {
	if client == nil {
		return false, protocol.ErrConfiguration
	}
	path, err := endpointprobe.SocketPath(client.runtimeBinding.Endpoint)
	if err != nil {
		return false, err
	}
	unavailable, refused, err := endpointprobe.Probe(ctx, path)
	if err != nil {
		return false, err
	}
	return !unavailable && !refused, nil
}

func attachPrivateDaemon(client *Client, daemonPath string) error {
	if client == nil {
		return protocol.ErrBinding
	}
	resolved, err := installedpath.Canonical(daemonPath)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	initializing := client.binding == client.runtimeBinding
	client.runtimeBinding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	client.runtimeBinding.ClientSHA256, client.runtimeBinding.DaemonSHA256 = "", ""
	client.runtimeBinding.DaemonExecutable = resolved
	if initializing {
		client.binding = client.runtimeBinding
	}
	return nil
}
