package control

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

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
func ProbeSavedPrivateCompatible(ctx context.Context, stateRoot string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	return probeSavedPrivateForPurpose(ctx, stateRoot, saved, options, selectPair, privateGenerationGeneral)
}

// ProbeSavedPrivateTaskObservation may read an equivalent same-generation
// recovery alias. Its caller must defer maintenance for that runtime binding.
// This probe never starts a daemon or grants submission or cleanup authority.
func ProbeSavedPrivateTaskObservation(ctx context.Context, stateRoot string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	return probeSavedPrivateForPurpose(ctx, stateRoot, saved, options, selectPair, privateGenerationTaskRead)
}

// ProbeSavedPrivateUpgradeControl lends exact saved-row observation and Stop
// during a drain. It creates/repairs nothing; all admission and cleanup gates
// remain fenced. Stop retains its existing permit and numeric identity leases.
func ProbeSavedPrivateUpgradeControl(ctx context.Context, stateRoot string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	return probeSavedPrivateForPurpose(ctx, stateRoot, saved, options, selectPair, privateGenerationUpgradeControl)
}

// ProbeSavedPrivateMaintenanceWithLock reuses the exact saved-generation
// observation policy while the caller retains an existing bootstrap EX.
// It never reacquires SH, provisions locks, repairs or grants task admission.
func ProbeSavedPrivateMaintenanceWithLock(ctx context.Context, stateRoot string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, error) {
	client, _, err := ObserveSavedPrivateMaintenanceWithLock(ctx, stateRoot, saved, options, selectPair)
	return client, err
}

// ObserveSavedPrivateMaintenanceWithLock preserves the maintenance probe's
// exact evaluations and cleanup. A reason is published only for clean not-ready
// results; errors retain their full graph and never publish a clean reason.
func ObserveSavedPrivateMaintenanceWithLock(ctx context.Context, stateRoot string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector) (*Client, PrivateSavedProbeNotReadyReason, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, stateRoot); err != nil {
		return nil, "", err
	}
	probeContext, cancel, options, err := prepareSavedPrivateProbeOptions(ctx, stateRoot, saved, options)
	if err != nil {
		return nil, "", err
	}
	defer cancel()
	observed, err := probeSavedPrivateCompatibleWithLock(probeContext, stateRoot, saved, options, selectPair, privateGenerationUpgradeControl)
	return finishSavedPrivateMaintenanceProbe(saved, observed, err)
}

// Finalization owns internal-client closure before publishing a clean reason.
func finishSavedPrivateMaintenanceProbe(saved task.SupervisorRef, observed privateSavedProbeObservation, err error) (*Client, PrivateSavedProbeNotReadyReason, error) {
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
func PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx context.Context, root string, saved, current task.SupervisorRef) (bool, error) {
	if err := requirePrivateMaintenanceLease(ctx, root); err != nil {
		return false, err
	}
	mapped, found, err := resolvePrivateSupervisorSuccessorWithLock(ctx, root, saved, privateGenerationUpgradeControl)
	return err == nil && found && mapped == current, err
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
		live := !lock.closed && !lock.retired && lock.file != nil && lock.file.Name() == filepath.Join(root, privateSupervisorDirectory, "bootstrap.lock")
		var err error
		if live {
			_, err = checkedBootstrapIdentity(root, lock.file)
		}
		lock.mu.Unlock()
		if live {
			return errors.Join(err, ctx.Err())
		}
	}
	return ErrBinding
}

func probeSavedPrivateForPurpose(ctx context.Context, stateRoot string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector, purpose privateGenerationPurpose) (*Client, error) {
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

func probeSavedPrivateCompatibleWithLock(ctx context.Context, root string, saved task.SupervisorRef, options Options, selectPair CompatiblePairSelector, purpose privateGenerationPurpose) (privateSavedProbeObservation, error) {
	published, found, err := savedPrivateProbeBinding(root, saved, purpose)
	if err != nil || !found {
		return privateSavedProbeObservation{reason: PrivateSavedProbeGenerationUnobservable}, err
	}
	_, resolution, err := privateProbeResolutions(published, options)
	if err != nil {
		return privateSavedProbeObservation{}, err
	}
	resolved, err := readPrivateConfig(published.ConfigPath, filepath.Dir(published.ConfigPath), resolution)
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
	if IsLegacyStateSupervisorClient(root, published) {
		return probeCompatibleSavedPair(ctx, root, saved, published, options, selectPair, purpose)
	}
	exact, verification, endpoint, err := probeExactPrivatePair(ctx, published, resolution, options)
	observed := privateSavedProbeObservation{client: exact, endpoint: endpoint}
	if err != nil {
		return observed, err
	}
	if verification.comparisonChanged() && purpose == privateGenerationTaskRead {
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
func savedPrivateProbeBinding(root string, saved task.SupervisorRef, purpose privateGenerationPurpose) (task.SupervisorRef, bool, error) {
	facts, err := loadPrivateGenerationFacts(root)
	if err != nil {
		return task.SupervisorRef{}, false, err
	}
	if purpose == privateGenerationTaskRead && facts.publishedFound && !task.SameSupervisorIdentity(saved, facts.published) {
		_, general, generalErr := facts.probeBinding(privateGenerationObservable, privateGenerationGeneral)
		if generalErr != nil || !general {
			return task.SupervisorRef{}, false, generalErr
		}
	}
	return facts.probeBinding(privateGenerationObservable, purpose)
}

// Exact snapshots require a connected canonical successor for both purposes.
// An unrelated complete generation stays not ready so its owner can be routed.
func verifyExactSavedPrivateObservation(ctx context.Context, root string, saved task.SupervisorRef, client *Client, observation PrivateEndpointObservation, purpose privateGenerationPurpose) (bool, PrivateSavedProbeNotReadyReason, error) {
	if !observation.ready() {
		return false, savedProbeEndpointReason(observation), nil
	}
	current, connected, err := resolvePrivateSupervisorSuccessorWithLock(ctx, root, saved, purpose)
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

func probeSavedPrivateRecoveryAlias(ctx context.Context, root string, saved, published task.SupervisorRef, options Options) (*Client, bool, PrivateEndpointObservation, error) {
	if !task.SameSupervisorIdentity(saved, published) {
		return nil, false, PrivateEndpointObservation{}, nil
	}
	alias, found, err := readValidatedPrivateRecoveryAlias(root)
	if err != nil || !found {
		return nil, false, PrivateEndpointObservation{}, err
	}
	if !alias.matches(published) {
		return nil, false, PrivateEndpointObservation{}, nil
	}
	client, err := bindPrivateRecoveryTransport(ctx, alias.record, saved, published.ClientExecutable, published.DaemonExecutable, options)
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

func probeCompatibleSavedPair(ctx context.Context, root string, saved, published task.SupervisorRef, options Options, selectPair CompatiblePairSelector, purpose privateGenerationPurpose) (privateSavedProbeObservation, error) {
	current, complete, err := compatiblePrivateProbeBinding(root, purpose)
	if err != nil || !complete {
		return privateSavedProbeObservation{reason: PrivateSavedProbeCompatibilityGenerationUnobservable}, err
	}
	if current != published {
		return privateSavedProbeObservation{}, ErrBinding
	}
	mapped, connected, err := resolvePrivateSupervisorSuccessorWithLock(ctx, root, saved, purpose)
	if err != nil || !connected {
		return privateSavedProbeObservation{reason: PrivateSavedProbeCompatibilityGenerationUnconnected}, err
	}
	if mapped != published {
		return privateSavedProbeObservation{}, ErrBinding
	}
	if selectPair == nil {
		return privateSavedProbeObservation{}, ErrConfiguration
	}
	clientExecutable, daemonExecutable, err := selectPair(ctx)
	if err != nil {
		if task.AllErrorCauses(err, compatiblePairUnavailable) {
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
		return observed, errors.Join(ErrBinding, err)
	}
	return observed, ctx.Err()
}

func compatiblePrivateProbeBinding(root string, purpose privateGenerationPurpose) (task.SupervisorRef, bool, error) {
	facts, err := loadPrivateGenerationFacts(root)
	if err != nil {
		return task.SupervisorRef{}, false, err
	}
	if facts.drain != nil && (purpose == privateGenerationTaskRead || purpose == privateGenerationUpgradeControl) {
		return facts.probeBinding(privateGenerationObservable, purpose)
	}
	return facts.probeBinding(privateGenerationComplete, purpose)
}

func compatiblePairUnavailable(cause error) bool {
	return errors.Is(cause, ErrCompatiblePairUnavailable)
}
