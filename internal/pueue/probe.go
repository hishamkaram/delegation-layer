package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type privateProbeScope uint8

const (
	privateProbeSnapshot privateProbeScope = iota
	privateProbeGroups
	privateProbeEndpoint
)

// ProbePrivate binds and observes the state-rooted endpoint without starting
// it or cleaning any supervisor rows. Read-only maintenance uses this probe so
// a terminal task observation cannot wake a stopped queue or reap ambiguous
// work while trying to remove one completed row. Its callers require a complete
// generation before attempting maintenance.
func ProbePrivate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (*Client, bool, error) {
	return probePrivateWithGate(ctx, clientExecutable, daemonExecutable, stateRoot, options, privateProbeSnapshot, generationphase.Complete, nil)
}

// ProbePrivateWithGate keeps an observation gate in the same generation lease
// as readiness. It can observe the published predecessor of a prepared migration;
// that readiness grants neither admission nor mutation authority.
func ProbePrivateWithGate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, gate func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error)) (*Client, bool, error) {
	return probePrivateWithGate(ctx, clientExecutable, daemonExecutable, stateRoot, options, privateProbeSnapshot, generationphase.Observable, gate)
}

// ProbePrivateGroupsWithGate uses Pueue's bounded group response for an
// admission that needs only endpoint liveness and default-group scheduling.
// It is deliberately narrower than ProbePrivateWithGate: bootstrap,
// recovery, migration, and task reconciliation retain their full status proof.
func ProbePrivateGroupsWithGate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, gate func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error)) (*Client, bool, error) {
	return probePrivateWithGate(ctx, clientExecutable, daemonExecutable, stateRoot, options, privateProbeGroups, generationphase.Complete, gate)
}

// ProbePrivateEndpointWithGate verifies the published private generation and
// checks its Unix endpoint without launching a Pueue control process. The gate
// may trust only durable records tied to the returned binding. Any incomplete,
// changed, or unavailable state returns ready=false so the caller can enter its
// exclusive lifecycle path and perform a protocol-level readiness check.
func ProbePrivateEndpointWithGate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, gate func(context.Context, *Client) (bool, error)) (*Client, bool, error) {
	var wrapped func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error)
	if gate != nil {
		wrapped = func(checkContext context.Context, client *Client, _ queuestatus.QueueSnapshot) (bool, error) {
			return gate(checkContext, client)
		}
	}
	return probePrivateWithGate(ctx, clientExecutable, daemonExecutable, stateRoot, options, privateProbeEndpoint, generationphase.Complete, wrapped)
}

// ProbePrivateGroupsWithBootstrapLock observes an already-published private
// supervisor while the caller holds WithBootstrapLock for stateRoot. It proves
// the current binding and endpoint through Pueue's bounded group response, so
// a repair limited to ordinary scheduling does not deserialize unrelated task
// rows. A missing, changed, incomplete, or refused generation returns ready=false; the
// caller must use the full lifecycle path before it can start or migrate one.
func ProbePrivateGroupsWithBootstrapLock(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (client *Client, groups map[string]queuestatus.Group, ready bool, resultErr error) {
	probeContext, cancel, options, err := privateProbeOptions(ctx, options)
	if err != nil {
		return nil, nil, false, err
	}
	defer cancel()
	client, snapshot, observation, resultErr := probePrivateReady(probeContext, clientExecutable, daemonExecutable, stateRoot, options, privateProbeGroups, generationphase.Complete)
	// An absent or refused endpoint is not ready here. The elected caller's
	// published or bootstrap branch re-observes it before its canonical
	// closure; this observation never closes or starts it.
	if resultErr != nil || !observation.ready() {
		if client != nil {
			closeErr := client.CloseAfterPending(resultErr)
			if resultErr != nil {
				resultErr = errors.Join(resultErr, closeErr)
			} else {
				resultErr = closeErr
			}
			client = nil
		}
		return nil, nil, false, resultErr
	}
	return client, snapshot.Groups, true, nil
}

// probePrivateWithGate is the observer projection of observePrivateWithGate:
// a refusal becomes its typed ErrBinding error and releases the client, while
// an absent endpoint stays (client, false, nil) as before.
func probePrivateWithGate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, scope privateProbeScope, required generationphase.Phase, gate func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error)) (*Client, bool, error) {
	client, ready, observation, err := observePrivateWithGate(ctx, clientExecutable, daemonExecutable, stateRoot, options, scope, required, gate)
	if refusal := observation.projectedError(); refusal != nil {
		return nil, false, errors.Join(refusal, client.CloseAfterPending(refusal))
	}
	return client, ready, err
}

// observePrivateWithGate observes the published generation under the shared
// lease. It returns the endpoint observation beside any operational error; a
// lease, gate, or close failure keeps the observed refusal as a cause and
// returns no client or observation.
func observePrivateWithGate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, scope privateProbeScope, required generationphase.Phase, gate func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error)) (client *Client, ready bool, observation PrivateEndpointObservation, resultErr error) {
	probeContext, cancel, options, err := privateProbeOptions(ctx, options)
	if err != nil {
		return nil, false, PrivateEndpointObservation{}, err
	}
	defer cancel()
	leasePresent, err := privateBootstrapLockPresent(stateRoot)
	if err != nil {
		return nil, false, PrivateEndpointObservation{}, err
	}
	if !leasePresent {
		// A fresh or incomplete root has no published generation to observe.
		// Leave it untouched; the admission owner will enter the exclusive
		// bootstrap path and provision the lifecycle boundary if needed.
		return nil, false, PrivateEndpointObservation{}, nil
	}
	resultErr = WithSupervisorLeaseContext(probeContext, stateRoot, func(lockedContext context.Context) error {
		var probeErr error
		var snapshot queuestatus.QueueSnapshot
		client, snapshot, observation, probeErr = probePrivateReady(lockedContext, clientExecutable, daemonExecutable, stateRoot, options, scope, required)
		if probeErr != nil || !observation.ready() || gate == nil {
			ready = observation.ready()
			return probeErr
		}
		ready, probeErr = gate(lockedContext, client, snapshot)
		return probeErr
	})
	if resultErr != nil {
		return nil, false, PrivateEndpointObservation{}, failPrivateTransitionClient(client, observation, resultErr)
	}
	return client, ready, observation, nil
}

func probePrivateReady(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, scope privateProbeScope, required generationphase.Phase) (*Client, queuestatus.QueueSnapshot, PrivateEndpointObservation, error) {
	published, found, err := completePrivateProbeBinding(stateRoot, required)
	if err != nil || !found {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	resolution, configResolution, err := privateProbeResolutions(published, options)
	if err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	configPath := supervisorroot.ConfigPath(stateRoot)
	resolved, err := configrecord.Read(configPath, filepath.Dir(configPath), configResolution)
	if err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	directoriesReady, err := privateProbeDirectoriesReady(resolved)
	if err != nil || !directoriesReady {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	client, snapshot, observation, err := probePublishedPrivateClient(ctx, published, clientExecutable, daemonExecutable, configPath, resolution, options, scope)
	if err != nil || client == nil {
		return client, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	if err = bindingrecord.Verify(stateRoot, client.Binding(), observation.ready()); err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, failPrivateTransitionClient(client, observation, err)
	}
	return client, snapshot, observation, nil
}

func completePrivateProbeBinding(stateRoot string, required generationphase.Phase) (supervisorref.SupervisorRef, bool, error) {
	facts, err := generationfacts.Load(stateRoot)
	if err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	return facts.ProbeBinding(required, generationphase.General)
}

func privateProbeResolutions(published supervisorref.SupervisorRef, options Options) (pathcontext.Context, pathcontext.Context, error) {
	resolution, err := privateResolution(options)
	if err != nil {
		return pathcontext.Context{}, pathcontext.Context{}, err
	}
	configResolution := resolution
	publishedResolution, present, err := pathcontext.FromBinding(published)
	if err != nil {
		return pathcontext.Context{}, pathcontext.Context{}, err
	}
	if present {
		// The published generation owns the environment used to resolve its
		// config and endpoint. Staged successor inventory cannot change it.
		configResolution = publishedResolution
	}
	return resolution, configResolution, nil
}

func privateProbeDirectoriesReady(resolved configpath.Resolved) (bool, error) {
	for _, directory := range []string{resolved.PueueDirectory, resolved.RuntimeDirectory} {
		info, err := os.Stat(directory)
		if prooferr.DecisionIs(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() {
			return false, fmt.Errorf("%w: private supervisor directory is not a directory", protocol.ErrConfiguration)
		}
		if err = privatepath.RejectSymlinks(directory); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Probe the published generation through its recorded installed paths while
// present. A caller-supplied installed transport is used only after positive
// absence or for a recognized historical state copy.
func probePublishedPrivateClient(ctx context.Context, published supervisorref.SupervisorRef, clientExecutable, daemonExecutable, configPath string, resolution pathcontext.Context, options Options, scope privateProbeScope) (*Client, queuestatus.QueueSnapshot, PrivateEndpointObservation, error) {
	var err error
	options, err = optionsForPublishedPrivateBinding(published, options)
	if err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	selected, err := recoveryselection.Client(published, clientExecutable)
	if err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, privatePublishedRecoveryError(err)
	}
	options.RuntimeClientExecutable = selected
	if options.Resolution != nil {
		resolution = *options.Resolution
	}
	selectedDaemon, err := recoveryselection.Daemon(published, daemonExecutable)
	if err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, privatePublishedRecoveryError(err)
	}
	return probeExactPublishedPrivateClient(ctx, published, selectedDaemon, resolution, options, scope, daemonExecutable != "")
}

func probeExactPublishedPrivateClient(ctx context.Context, published supervisorref.SupervisorRef, daemonExecutable string, resolution pathcontext.Context, options Options, scope privateProbeScope, transportSupplied bool) (*Client, queuestatus.QueueSnapshot, PrivateEndpointObservation, error) {
	options.Resolution = &resolution
	client, err := NewClient(published, options)
	if err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	if err = client.verify(ctx); err != nil {
		if prooferr.DecisionIs(err, protocol.ErrBinding) {
			return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, nil
		}
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	if err = attachPrivateDaemon(client, daemonExecutable); err != nil {
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, err
	}
	if transportSupplied {
		// Explicit installed transport cannot replace the published generation.
		client.binding = published
	}
	return probeVerifiedPrivateClient(ctx, client, scope)
}

func probeVerifiedPrivateClient(ctx context.Context, client *Client, scope privateProbeScope) (*Client, queuestatus.QueueSnapshot, PrivateEndpointObservation, error) {
	switch scope {
	case privateProbeEndpoint:
		// The socket-only probe proves readiness alone; it never supplies an
		// absent or refused fact without a completed command.
		ready, readyErr := privateClientReadyEndpoint(ctx, client)
		if readyErr != nil || !ready {
			return client, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, readyErr
		}
		return client, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{state: PrivateEndpointReady}, nil
	case privateProbeGroups:
		groups, observation, groupErr := privateClientObserveGroups(ctx, client)
		return client, queuestatus.QueueSnapshot{Groups: groups}, observation, groupErr
	case privateProbeSnapshot:
		snapshot, observation, readyErr := privateClientObserveSnapshot(ctx, client, false)
		return client, snapshot, observation, readyErr
	default:
		return nil, queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, errors.Join(protocol.ErrConfiguration, client.CloseAfterPending(nil))
	}
}
