package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// savedPrivateProbe carries normalized options and the observed client. The
// separately returned finite context remains explicit: recovery retains it
// across its exclusive phase, while a warm-only observation cancels on return.
type savedPrivateProbe struct {
	options Options
	client  *Client
}

func prepareSavedPrivateProbe(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (context.Context, context.CancelFunc, savedPrivateProbe, error) {
	probeContext, cancel, options, err := prepareSavedPrivateProbeOptions(ctx, stateRoot, saved, options)
	if err != nil {
		return nil, nil, savedPrivateProbe{}, err
	}
	client, err := probeSavedPrivate(probeContext, stateRoot, saved, clientExecutable, daemonExecutable, options)
	if err != nil {
		cancel()
		return nil, nil, savedPrivateProbe{}, err
	}
	return probeContext, cancel, savedPrivateProbe{options: options, client: client}, nil
}

func prepareSavedPrivateProbeOptions(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options) (context.Context, context.CancelFunc, Options, error) {
	if !supervisorroot.IsPrivateConfig(stateRoot, saved.ConfigPath) {
		return nil, nil, Options{}, fmt.Errorf("%w: supervisor config is not private to the state root", protocol.ErrConfiguration)
	}
	if err := generationref.Validate(saved); err != nil {
		return nil, nil, Options{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	probeContext, cancel, options, err := privateBootstrapOptions(ctx, options)
	if err != nil {
		return nil, nil, Options{}, err
	}
	options, err = optionsForSavedBinding(saved, options)
	if err != nil {
		cancel()
		return nil, nil, Options{}, err
	}
	// Validate the exact saved config before any endpoint or client probe. An
	// absent config must remain ErrBinding, not Bind's later ErrConfiguration.
	if err = validateSavedPrivateProbeConfig(stateRoot, saved, options); err != nil {
		cancel()
		return nil, nil, Options{}, err
	}
	return probeContext, cancel, options, nil
}

// validateSavedPrivateProbeConfig reads the required saved config through the
// canonical resolver and isolation policy. Generation preparation alone owns
// creation of derived directories. Their absence is observed later, after the
// published generation and its record dependencies have been validated.
func validateSavedPrivateProbeConfig(stateRoot string, saved supervisorref.SupervisorRef, options Options) error {
	resolution, err := privateResolution(options)
	if err != nil {
		return err
	}
	if err = privatepath.RejectSymlinks(saved.ConfigPath); err != nil {
		return err
	}
	if _, err = os.Stat(saved.ConfigPath); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("saved private supervisor config is unavailable: %w", err))
	}
	_, err = configrecord.Read(saved.ConfigPath, filepath.Join(stateRoot, privatepath.SupervisorDirectory), resolution)
	return err
}

// CompatiblePairSelector selects the installed executable pair. It is
// called at most once, inside the same shared observation, only when the exact
// published pair cannot verify and canonical completion permits compatibility.
type CompatiblePairSelector func(context.Context) (clientExecutable, daemonExecutable string, err error)

// ErrCompatiblePairUnavailable is a selector's positive no-candidate fact.
// Independent lookup, context or cleanup faults must remain separate causes.
var ErrCompatiblePairUnavailable = errors.New("compatible supervisor pair unavailable")

// PrivateSavedProbeNotReadyReason names only the existing branch observed by
// a completed saved maintenance probe. It grants no lifecycle authority.
type PrivateSavedProbeNotReadyReason string

const (
	PrivateSavedProbeNotReady                            PrivateSavedProbeNotReadyReason = "not_ready"
	PrivateSavedProbeGenerationUnobservable              PrivateSavedProbeNotReadyReason = "published_generation_unobservable"
	PrivateSavedProbeDirectoriesAbsent                   PrivateSavedProbeNotReadyReason = "directories_absent"
	PrivateSavedProbeConfigBindingChanged                PrivateSavedProbeNotReadyReason = "config_binding_changed"
	PrivateSavedProbeBindingChanged                      PrivateSavedProbeNotReadyReason = "binding_changed"
	PrivateSavedProbeEndpointAbsent                      PrivateSavedProbeNotReadyReason = "endpoint_absent"
	PrivateSavedProbeEndpointRefused                     PrivateSavedProbeNotReadyReason = "endpoint_refused"
	PrivateSavedProbeGenerationUnconnected               PrivateSavedProbeNotReadyReason = "saved_generation_unconnected"
	PrivateSavedProbeObservedGenerationMismatch          PrivateSavedProbeNotReadyReason = "observed_generation_mismatch"
	PrivateSavedProbeCompatibilityGenerationUnobservable PrivateSavedProbeNotReadyReason = "compatibility_generation_unobservable"
	PrivateSavedProbeCompatibilityGenerationUnconnected  PrivateSavedProbeNotReadyReason = "compatibility_saved_generation_unconnected"
	PrivateSavedProbeCompatiblePairUnavailable           PrivateSavedProbeNotReadyReason = "compatible_pair_unavailable"
)

// The canonical probe builds this value from work it already performed. Raw
// endpoint causes remain internal; only a clean not-ready reason is projected.
type privateSavedProbeObservation struct {
	client   *Client
	ready    bool
	endpoint PrivateEndpointObservation
	reason   PrivateSavedProbeNotReadyReason
}

func savedProbeEndpointReason(observation PrivateEndpointObservation) PrivateSavedProbeNotReadyReason {
	switch observation.State() {
	case PrivateEndpointReady:
		return ""
	case PrivateEndpointAbsent:
		return PrivateSavedProbeEndpointAbsent
	case PrivateEndpointRefused:
		return PrivateSavedProbeEndpointRefused
	default:
		return PrivateSavedProbeNotReady
	}
}

// ProbeSavedPrivateCompatible preserves the exact observable probe first,
// including same-generation recovery aliases. This probe never starts, repairs,
// publishes, or mutates the queue. The caller owns a returned client; its later
// operations retain their canonical policies. Nil with nil error means not ready.
func ProbeSavedPrivateCompatible(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	return probeSavedPrivateForPurpose(ctx, stateRoot, saved, options, selectPair, generationphase.General)
}

// ProbeSavedPrivateTaskObservation may read an equivalent same-generation
// recovery alias. Its caller must defer maintenance for that runtime binding.
// This probe never starts a daemon or grants submission or cleanup authority.
func ProbeSavedPrivateTaskObservation(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	return probeSavedPrivateForPurpose(ctx, stateRoot, saved, options, selectPair, generationphase.TaskRead)
}

// ProbeSavedPrivateUpgradeControl lends exact saved-row observation and Stop
// during a drain. It creates/repairs nothing; all admission and cleanup gates
// remain fenced. Stop retains its existing permit and numeric identity leases.
func ProbeSavedPrivateUpgradeControl(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	return probeSavedPrivateForPurpose(ctx, stateRoot, saved, options, selectPair, generationphase.UpgradeControl)
}

// ProbeSavedPrivateMaintenanceWithLock reuses the exact saved-generation
// observation policy while the caller retains an existing bootstrap EX.
// It never reacquires SH, provisions locks, repairs or grants task admission.
func ProbeSavedPrivateMaintenanceWithLock(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	client, _, err := ObserveSavedPrivateMaintenanceWithLock(ctx, stateRoot, saved, options, selectPair)
	return client, err
}

// ObserveSavedPrivateMaintenanceWithLock preserves the maintenance probe's
// exact evaluations and cleanup. A reason is published only for clean not-ready
// results; errors retain their full graph and never publish a clean reason.
func ObserveSavedPrivateMaintenanceWithLock(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, PrivateSavedProbeNotReadyReason, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, stateRoot); err != nil {
		return nil, "", err
	}
	probeContext, cancel, options, err := prepareSavedPrivateProbeOptions(ctx, stateRoot, saved, options)
	if err != nil {
		return nil, "", err
	}
	defer cancel()
	observed, err := probeSavedPrivateCompatibleWithLock(probeContext, stateRoot, saved, options, selectPair, generationphase.UpgradeControl)
	return finishSavedPrivateMaintenanceProbe(saved, observed, err)
}

// Finalization owns internal-client closure before publishing a clean reason.
func finishSavedPrivateMaintenanceProbe(saved supervisorref.SupervisorRef, observed privateSavedProbeObservation, err error) (*Client, PrivateSavedProbeNotReadyReason, error) {
	if err != nil {
		client, finishErr := finishSavedPrivateProbe(saved, nil, false, failPrivateTransitionClient(observed.client, observed.endpoint, err))
		return client, "", finishErr
	}
	client, err := finishSavedPrivateProbe(saved, observed.client, observed.ready, nil)
	if err != nil || client != nil {
		return client, "", err
	}
	return nil, observed.reason, nil
}

// PrivateSupervisorMaintenanceGenerationMatchesWithLock validates the mapped
// current predecessor through the canonical resolver. Historical membership
// alone is insufficient. The caller retains an actual root bootstrap SH/EX.
// It is the report form and issues no barrier; a caller that acts on a match
// uses ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock.
func PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx context.Context, root string, saved, current supervisorref.SupervisorRef) (bool, error) {
	if err := requirePrivateMaintenanceLease(ctx, root); err != nil {
		return false, err
	}
	mapped, found, err := generationfacts.Resolve(ctx, root, saved, generationphase.UpgradeControl)
	return err == nil && found && mapped == current, err
}

// ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock is the acting
// form: a match is returned only after the directory holding the records it
// was read from is acknowledged, so a maintenance transition never follows a
// generation a crash could still drop. A mismatch is never proven.
func ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx context.Context, root string, saved, current supervisorref.SupervisorRef) (bool, error) {
	matched, err := PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx, root, saved, current)
	if err != nil || !matched {
		return false, err
	}
	if err = recordfile.Acknowledge(filepath.Join(root, privatepath.SupervisorDirectory)); err != nil {
		return false, err
	}
	return true, nil
}

func requirePrivateMaintenanceLease(ctx context.Context, root string) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, lock := range controlLeaseContextFrom(ctx).locks {
		lock.mu.Lock()
		live := !lock.closed && !lock.retired && lock.file != nil && lock.file.Name() == filepath.Join(root, privatepath.SupervisorDirectory, "bootstrap.lock")
		var err error
		if live {
			_, err = checkedBootstrapIdentity(root, lock.file)
		}
		lock.mu.Unlock()
		if live {
			return errors.Join(err, ctx.Err())
		}
	}
	return protocol.ErrBinding
}

func probeSavedPrivateForPurpose(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector, purpose generationphase.Purpose) (*Client, error) {
	probeContext, cancel, options, err := prepareSavedPrivateProbeOptions(ctx, stateRoot, saved, options)
	if err != nil {
		return nil, err
	}
	defer cancel()
	present, err := privateBootstrapLockPresent(stateRoot)
	if err != nil || !present {
		return nil, err
	}
	var observed privateSavedProbeObservation
	err = WithSupervisorLeaseContext(probeContext, stateRoot, func(locked context.Context) error {
		var probeErr error
		observed, probeErr = probeSavedPrivateCompatibleWithLock(locked, stateRoot, saved, options, selectPair, purpose)
		return probeErr
	})
	if err != nil {
		return finishSavedPrivateProbe(saved, nil, false, failPrivateTransitionClient(observed.client, observed.endpoint, err))
	}
	return finishSavedPrivateProbe(saved, observed.client, observed.ready, nil)
}

func probeSavedPrivateCompatibleWithLock(ctx context.Context, root string, saved supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector, purpose generationphase.Purpose) (privateSavedProbeObservation, error) {
	published, found, err := savedPrivateProbeBinding(root, saved, purpose)
	if err != nil || !found {
		return privateSavedProbeObservation{reason: PrivateSavedProbeGenerationUnobservable}, err
	}
	_, resolution, err := privateProbeResolutions(published, options)
	if err != nil {
		return privateSavedProbeObservation{}, err
	}
	resolved, err := configrecord.Read(published.ConfigPath, filepath.Dir(published.ConfigPath), resolution)
	if err != nil {
		return privateSavedProbeObservation{}, err
	}
	directories, err := privateProbeDirectoriesReady(resolved)
	if err != nil || !directories {
		return privateSavedProbeObservation{reason: PrivateSavedProbeDirectoriesAbsent}, err
	}
	// The published generation owns resolution, independently of the saved
	// predecessor or the future installation selected only on fallback.
	if published.ResolutionOS != "" {
		options.Resolution = nil
		options, err = optionsForSavedBinding(published, options)
		if err != nil {
			return privateSavedProbeObservation{}, err
		}
	}
	if legacyref.IsLegacyStateSupervisorClient(root, published) {
		return probeCompatibleSavedPair(ctx, root, saved, published, options, selectPair, purpose)
	}
	exact, verification, endpoint, err := probeExactPrivatePair(ctx, published, resolution, options)
	observed := privateSavedProbeObservation{client: exact, endpoint: endpoint}
	if err != nil {
		return observed, err
	}
	if verification.comparisonChanged() && purpose == generationphase.TaskRead {
		if closeErr := exact.Close(); closeErr != nil {
			return privateSavedProbeObservation{}, closeErr
		}
		client, ready, aliasEndpoint, aliasErr := probeSavedPrivateRecoveryAlias(ctx, root, saved, published, options)
		return privateSavedProbeObservation{client: client, ready: ready, endpoint: aliasEndpoint, reason: PrivateSavedProbeNotReady}, aliasErr
	}
	if verification == privateProbePairUnverified {
		return probeCompatibleSavedPair(ctx, root, saved, published, options, selectPair, purpose)
	}
	ready, reason, verifyErr := verifyExactSavedPrivateObservation(ctx, root, saved, exact, endpoint, purpose)
	observed.ready, observed.reason = ready, savedProbePairReason(verification, reason)
	return observed, verifyErr
}

// Only TaskRead's additional alias equivalence requires the same saved
// generation. General readiness keeps connected completed successors intact.
func savedPrivateProbeBinding(root string, saved supervisorref.SupervisorRef, purpose generationphase.Purpose) (supervisorref.SupervisorRef, bool, error) {
	facts, err := generationfacts.Load(root)
	if err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if purpose == generationphase.TaskRead && facts.PublishedFound && !supervisorref.SameSupervisorIdentity(saved, facts.Published) {
		_, general, generalErr := facts.ProbeBinding(generationphase.Observable, generationphase.General)
		if generalErr != nil || !general {
			return supervisorref.SupervisorRef{}, false, generalErr
		}
	}
	return facts.ProbeBinding(generationphase.Observable, purpose)
}

// Exact snapshots require a connected canonical successor for both purposes.
// An unrelated complete generation stays not ready so its owner can be routed.
func verifyExactSavedPrivateObservation(ctx context.Context, root string, saved supervisorref.SupervisorRef, client *Client, observation PrivateEndpointObservation, purpose generationphase.Purpose) (bool, PrivateSavedProbeNotReadyReason, error) {
	if !observation.ready() {
		return false, savedProbeEndpointReason(observation), nil
	}
	current, connected, err := generationfacts.Resolve(ctx, root, saved, purpose)
	if err != nil {
		return false, "", err
	}
	if !connected {
		return false, PrivateSavedProbeGenerationUnconnected, nil
	}
	if current != client.Binding() {
		return false, PrivateSavedProbeObservedGenerationMismatch, nil
	}
	return true, "", nil
}

func probeSavedPrivateRecoveryAlias(ctx context.Context, root string, saved, published supervisorref.SupervisorRef, options Options) (*Client, bool, PrivateEndpointObservation, error) {
	if !supervisorref.SameSupervisorIdentity(saved, published) {
		return nil, false, PrivateEndpointObservation{}, nil
	}
	alias, found, err := recoveryconfig.ReadAlias(root)
	if err != nil || !found {
		return nil, false, PrivateEndpointObservation{}, err
	}
	if !alias.Matches(published) {
		return nil, false, PrivateEndpointObservation{}, nil
	}
	client, err := bindPrivateRecoveryTransport(ctx, alias.Record, saved, published.ClientExecutable, published.DaemonExecutable, options)
	if err != nil {
		return nil, false, PrivateEndpointObservation{}, err
	}
	client, _, observation, err := probeVerifiedPrivateClient(ctx, client, privateProbeSnapshot)
	if err != nil || !observation.ready() {
		return client, false, observation, err
	}
	err = client.verifyPrivateTaskObservationWithLock(ctx, root)
	return client, err == nil, observation, err
}

func probeCompatibleSavedPair(ctx context.Context, root string, saved, published supervisorref.SupervisorRef, options Options, selectPair CompatiblePairSelector, purpose generationphase.Purpose) (privateSavedProbeObservation, error) {
	current, complete, err := compatiblePrivateProbeBinding(root, purpose)
	if err != nil || !complete {
		return privateSavedProbeObservation{reason: PrivateSavedProbeCompatibilityGenerationUnobservable}, err
	}
	if current != published {
		return privateSavedProbeObservation{}, protocol.ErrBinding
	}
	mapped, connected, err := generationfacts.Resolve(ctx, root, saved, purpose)
	if err != nil || !connected {
		return privateSavedProbeObservation{reason: PrivateSavedProbeCompatibilityGenerationUnconnected}, err
	}
	if mapped != published {
		return privateSavedProbeObservation{}, protocol.ErrBinding
	}
	if selectPair == nil {
		return privateSavedProbeObservation{}, protocol.ErrConfiguration
	}
	clientExecutable, daemonExecutable, err := selectPair(ctx)
	if err != nil {
		if prooferr.AllErrorCauses(err, compatiblePairUnavailable) {
			return privateSavedProbeObservation{reason: PrivateSavedProbeCompatiblePairUnavailable}, nil
		}
		return privateSavedProbeObservation{}, err
	}
	observed, err := observePrivateCompatiblePair(ctx, saved, published, clientExecutable, daemonExecutable, options)
	if err != nil || !observed.ready {
		return observed, err
	}
	current, complete, err = compatiblePrivateProbeBinding(root, purpose)
	if err != nil || !complete || current != published {
		observed.ready = false
		return observed, prooferr.Classify(protocol.ErrBinding, err)
	}
	return observed, ctx.Err()
}

func compatiblePrivateProbeBinding(root string, purpose generationphase.Purpose) (supervisorref.SupervisorRef, bool, error) {
	facts, err := generationfacts.Load(root)
	if err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if facts.Drain != nil && (purpose == generationphase.TaskRead || purpose == generationphase.UpgradeControl) {
		return facts.ProbeBinding(generationphase.Observable, purpose)
	}
	return facts.ProbeBinding(generationphase.Complete, purpose)
}

func compatiblePairUnavailable(cause error) bool {
	return errors.Is(cause, ErrCompatiblePairUnavailable)
}

func probePrivateCompatiblePair(ctx context.Context, saved, expected supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (*Client, bool, error) {
	observed, err := observePrivateCompatiblePair(ctx, saved, expected, clientExecutable, daemonExecutable, options)
	return observed.client, observed.ready, err
}

func observePrivateCompatiblePair(ctx context.Context, saved, expected supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (privateSavedProbeObservation, error) {
	client, observation, err := bindPrivateTransitionClient(ctx, clientExecutable, daemonExecutable, expected.ConfigPath, options, false)
	if err != nil {
		return privateSavedProbeObservation{endpoint: observation}, err
	}
	// A compatible pair never closes or starts a stopped generation, so its
	// refusal stays the observer error.
	if refusal := observation.projectedError(); refusal != nil {
		return privateSavedProbeObservation{endpoint: observation}, errors.Join(refusal, client.CloseAfterPending(refusal))
	}
	if !supervisorref.SameSupervisorIdentity(client.Binding(), expected) {
		return privateSavedProbeObservation{endpoint: observation}, prooferr.Classify(protocol.ErrBinding, client.Close())
	}
	if !observation.ready() {
		return privateSavedProbeObservation{endpoint: observation, reason: savedProbeEndpointReason(observation)}, client.Close()
	}
	// A compatible pair is a runtime client only. The completed generation is
	// the compatibility authority; the saved task reference remains the
	// durable authority while the endpoint is live.
	client.binding = saved
	return privateSavedProbeObservation{client: client, ready: true, endpoint: observation}, nil
}
