package privateadmission

import (
	"context"
	"errors"
	"fmt"
	"os"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func PreparePrivateAdmissionSupervisorContext(ctx context.Context, lookup installation.ExecutableLookup, store *taskdir.Store, options pueue.Options) (*pueue.Client, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if store == nil {
		return nil, errors.New("missing inspection state store")
	}
	for {
		probe, err := ProbeWithLookup(ctx, lookup, store, options)
		if err != nil || probe.Client != nil {
			return probe.Client, err
		}
		supervisor, acquired, transitionErr := electPrivateAdmissionTransition(ctx, lookup, store, options)
		if transitionErr != nil {
			return nil, ClosePrivateAdmissionTransition(supervisor, transitionErr)
		}
		if acquired {
			if supervisor == nil {
				return nil, queueprotocol.ErrConfiguration
			}
			return supervisor, nil
		}
		if err := pueue.WaitForPrivateTransition(ctx, store.Root); err != nil {
			return nil, err
		}
	}
}

func electPrivateAdmissionTransition(ctx context.Context, lookup installation.ExecutableLookup, store *taskdir.Store, options pueue.Options) (*pueue.Client, bool, error) {
	var supervisor *pueue.Client
	acquired, err := pueue.TryWithPrivateTransition(ctx, store.Root, func() error {
		var probeErr error
		probe, probeErr := ProbeWithLookup(ctx, lookup, store, options)
		supervisor = probe.Client
		if probeErr != nil || supervisor != nil {
			return probeErr
		}
		return pueue.WithBootstrapLockContext(ctx, store.Root, func(lockedContext context.Context) error {
			var prepareErr error
			supervisor, prepareErr = PreparePrivateAdmissionTransition(lockedContext, lookup, store, options)
			return prepareErr
		})
	})
	return supervisor, acquired, err
}

func PreparePrivateAdmissionTransition(ctx context.Context, lookup installation.ExecutableLookup, store *taskdir.Store, options pueue.Options) (*pueue.Client, error) {
	configExisted, err := privateSupervisorConfigExisted(store.Root)
	if err != nil {
		return nil, err
	}
	if err = pueue.EnsurePrivateTaskObservationWithBootstrapLock(store.Root); err != nil {
		return nil, err
	}
	// Preserve the canonical recovery owner's classification of unreadable
	// publication, witness and transition records before any live refresh.
	if _, err = pueue.ObservePublishedPrivatePairWithLock(ctx, store.Root, options); err != nil {
		return nil, err
	}
	// A live transport refresh owns no generation replacement. Completed history
	// can forbid replacing this binding without forbidding runtime capability evidence.
	clientExecutable, daemonExecutable, _, err := privateAdmissionTransport(ctx, lookup, store.Root)
	if err != nil {
		return nil, err
	}
	supervisor, ready, err := repairLivePrivateAdmissionTransition(ctx, store, options, configExisted, clientExecutable, daemonExecutable)
	if err != nil || ready {
		return supervisor, err
	}
	if err = supervisorbinding.ReconcilePublishedSupervisorWithLock(ctx, store, options, lookup, false); err != nil {
		return nil, err
	}
	supervisor, ready, err = repairLivePrivateAdmissionTransition(ctx, store, options, configExisted, clientExecutable, daemonExecutable)
	if err != nil || ready {
		return supervisor, err
	}
	supervisor, published, err := pueue.PreparePublishedPrivateWithLock(ctx, store.Root, options)
	if err != nil {
		return nil, err
	}
	if published {
		return restartPublishedPrivateAdmission(ctx, store, supervisor, configExisted)
	}
	return bootstrapPrivateAdmission(ctx, lookup, store, options, configExisted)
}

func repairLivePrivateAdmissionTransition(ctx context.Context, store *taskdir.Store, options pueue.Options, configExisted bool, clientExecutable, daemonExecutable string) (*pueue.Client, bool, error) {
	supervisor, groups, ready, err := pueue.ProbePrivateGroupsWithBootstrapLock(ctx, clientExecutable, daemonExecutable, store.Root, options)
	if err != nil || !ready {
		return supervisor, ready, err
	}
	if err = resolvePrivateAdmissionMigrationWithBootstrapLock(ctx, store, supervisor, configExisted, true); err != nil {
		return supervisor, true, err
	}
	configured, err := supervisorscheduling.OrdinarySchedulingConfiguredGroups(store.Root, supervisor.RuntimeBinding(), groups)
	if err != nil || configured {
		return supervisor, true, err
	}
	err = supervisorscheduling.RepairOrdinarySchedulingWithBootstrapLock(ctx, store.Root, supervisor)
	return supervisor, true, err
}

func restartPublishedPrivateAdmission(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, configExisted bool) (*pueue.Client, error) {
	if supervisor == nil {
		return nil, queueprotocol.ErrConfiguration
	}
	if err := resolvePrivateAdmissionMigrationWithBootstrapLock(ctx, store, supervisor, configExisted, false); err != nil {
		return supervisor, err
	}
	if err := supervisor.StartPrivate(ctx, store.Root); err != nil {
		return supervisor, err
	}
	return supervisor, supervisorscheduling.EnsureOrdinarySchedulingWithBootstrapLock(ctx, store.Root, supervisor)
}

func bootstrapPrivateAdmission(ctx context.Context, lookup installation.ExecutableLookup, store *taskdir.Store, options pueue.Options, configExisted bool) (*pueue.Client, error) {
	clientExecutable, daemonExecutable, err := installation.ResolvePrivateSupervisorExecutables(lookup)
	if err != nil {
		return nil, err
	}
	supervisor, err := pueue.PreparePrivateWithLock(ctx, clientExecutable, daemonExecutable, store.Root, options)
	if err != nil {
		return nil, err
	}
	if err = resolvePrivateAdmissionMigrationWithBootstrapLock(ctx, store, supervisor, configExisted, false); err != nil {
		return supervisor, err
	}
	if err = supervisor.StartPrivate(ctx, store.Root); err != nil {
		return supervisor, err
	}
	if err = supervisor.EnsurePrivateSupervisorBindingWithLock(ctx, store.Root); err != nil {
		return supervisor, err
	}
	return supervisor, supervisorscheduling.EnsureOrdinarySchedulingWithBootstrapLock(ctx, store.Root, supervisor)
}

func ClosePrivateAdmissionTransition(supervisor *pueue.Client, err error) error {
	if supervisor == nil {
		return err
	}
	return errors.Join(err, supervisor.CloseAfterPending(err))
}

// Healthy admission observes a published generation under a shared lease.
// Missing or incomplete bootstrap falls through to the exclusive transition,
// which rechecks all state before any start or identity publication.
// AdmissionReadiness is a passive projection; only the resident may repair a miss.
type AdmissionReadiness uint8

const (
	AdmissionNotReady AdmissionReadiness = iota
	AdmissionReady
	AdmissionSchedulingRefreshRequired
)

type Probe struct {
	Client    *pueue.Client
	Readiness AdmissionReadiness
}

func ProbePrivateAdmissionSupervisor(ctx context.Context, store *taskdir.Store, clientExecutable, daemonExecutable string, options pueue.Options) (*pueue.Client, error) {
	probe, err := probePrivateAdmissionSupervisor(ctx, store, clientExecutable, daemonExecutable, options)
	return probe.Client, err
}

func probePrivateAdmissionSupervisor(ctx context.Context, store *taskdir.Store, clientExecutable, daemonExecutable string, options pueue.Options) (Probe, error) {
	state := AdmissionNotReady
	client, ready, err := pueue.ProbePrivateEndpointWithGate(ctx, clientExecutable, daemonExecutable, store.Root, options, func(checkContext context.Context, current *pueue.Client) (bool, error) {
		if err := rejectPrivateAdmissionMigrationAfterEndpointProbe(checkContext, store, current, true); err != nil {
			if prooferr.DecisionIs(err, supervisorgeneration.ErrExternalInspectionHandoffRequired) {
				return false, nil
			}
			return false, err
		}
		observationReady, err := pueue.PrivateTaskObservationReady(store.Root)
		if err != nil || !observationReady {
			return false, err
		}
		recorded, err := supervisorscheduling.OrdinarySchedulingRecorded(store.Root, current.RuntimeBinding())
		if err == nil && !recorded {
			state = AdmissionSchedulingRefreshRequired
		}
		return recorded, err
	})
	if err != nil {
		return Probe{}, err
	}
	if !ready {
		return Probe{Readiness: state}, client.Close()
	}
	return Probe{Client: client, Readiness: AdmissionReady}, nil
}

// Preliminary selection never supplies authority. Canonical probes retain faults
// from malformed records or unavailable selections and revalidate under their lease.
func privateAdmissionTransport(ctx context.Context, lookup installation.ExecutableLookup, root string) (string, string, bool, error) {
	published, found, readErr := bindingrecord.Read(root)
	needsPair := false
	if readErr == nil && found {
		missing, pairErr := pueue.PrivateSupervisorPairMissing(published)
		needsPair = pairErr == nil && (missing || legacyref.IsLegacyStateSupervisorClient(root, published))
	}
	if !needsPair {
		// Record and metadata faults belong to the canonical probe, which
		// retains their exact wrapped cause instead of replacing it with lookup.
		return "", "", false, nil
	}
	client, daemon, err := supervisorbinding.ResolveCompatiblePrivatePair(ctx, lookup)
	if err != nil && prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, pueue.ErrCompatiblePairUnavailable) }) {
		return "", "", false, nil
	}
	return client, daemon, err == nil, err
}

func ProbeWithLookup(ctx context.Context, lookup installation.ExecutableLookup, store *taskdir.Store, options pueue.Options) (Probe, error) {
	client, daemon, selected, err := privateAdmissionTransport(ctx, lookup, store.Root)
	if err != nil {
		return Probe{}, err
	}
	if selected {
		probe, err := probePrivateAdmissionSupervisor(ctx, store, client, daemon, options)
		if err != nil || probe.Readiness != AdmissionNotReady {
			return probe, err
		}
	}
	return probePrivateAdmissionSupervisor(ctx, store, "", "", options)
}

func privateSupervisorConfigExisted(root string) (bool, error) {
	_, err := os.Stat(supervisorroot.ConfigPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// rejectPrivateAdmissionMigrationAfterEndpointProbe reuses the liveness proof
// already established by the warm endpoint probe or a protocol-level group
// probe. It avoids an identical full status observation solely to decide
// whether a published live endpoint may remain in place.
func rejectPrivateAdmissionMigrationAfterEndpointProbe(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, configExisted bool) error {
	return RejectPrivateAdmissionMigrationWithEndpointProof(ctx, store, supervisor, configExisted, true)
}

// RejectPrivateAdmissionMigrationWithEndpointProof is the admission probe's
// gate: it reports whether the current generation admits this supervisor and
// proves nothing, so it never authorizes a start or a publication.
func RejectPrivateAdmissionMigrationWithEndpointProof(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, configExisted, endpointProvenLive bool) error {
	return rejectPrivateAdmissionMigration(ctx, store, supervisor, configExisted, endpointProvenLive, supervisorgeneration.ResolveGenerationWithLock)
}

// rejectPrivateAdmissionMigrationBeforeTransition is the same gate for the
// exclusive admission transition, which starts a daemon, repairs scheduling
// or publishes a binding when the gate passes: the inspection head the
// decision rests on is proven first.
func rejectPrivateAdmissionMigrationBeforeTransition(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, configExisted, endpointProvenLive bool) error {
	return rejectPrivateAdmissionMigration(ctx, store, supervisor, configExisted, endpointProvenLive, supervisorgeneration.ProveGenerationWithLock)
}

// generationResolver is ResolveGenerationWithLock for a report or
// ProveGenerationWithLock for a caller that acts on the generation.
type generationResolver func(context.Context, *taskdir.Store, supervisorref.SupervisorRef) (supervisorgeneration.Generation, error)

func rejectPrivateAdmissionMigration(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, configExisted, endpointProvenLive bool, resolveGeneration generationResolver) error {
	if store == nil || supervisor == nil {
		return errors.New("missing private admission supervisor")
	}
	// Runtime restart is an admission fence, never permission for ordinary
	// bootstrap recovery or a request to migrate the existing generation.
	if pending, err := restartview.Pending(ctx, store.Root); err != nil {
		return err
	} else if pending {
		return restartstate.ErrPrivateRuntimeRestartPending
	}
	resolution, err := resolveGeneration(ctx, store, supervisor.Binding())
	if err != nil {
		return err
	}
	if resolution.PrivateAuthority {
		if resolution.Active == supervisor.Binding() {
			return nil
		}
		return fmt.Errorf("%w: admission supervisor is not the active private generation", grouprecord.ErrGroupMigrationRequired)
	}
	if !resolution.GroupPresent {
		if !configExisted {
			return nil
		}
		bootstrapPending, bootstrapErr := pueue.PrivateBootstrapPending(store.Root)
		if bootstrapErr != nil {
			return bootstrapErr
		}
		if bootstrapPending {
			// A Delegate-owned bootstrap marker proves that this config was
			// created by a startup interrupted before identity publication.
			// It is safe to retry that same bootstrap; an unmarked config-only
			// root remains an unverified predecessor and fails closed below.
			return nil
		}
		if endpointProvenLive {
			return nil
		}
		return supervisor.VerifyPrivateMigrationEndpoint(ctx, store.Root)
	}
	if supervisorref.SameSupervisorIdentity(resolution.Active, supervisor.Binding()) {
		return nil
	}
	if !supervisorroot.IsPrivateConfig(store.Root, resolution.GroupHead.Supervisor.ConfigPath) {
		return fmt.Errorf("%w: Delegate does not migrate an existing external supervisor", grouprecord.ErrGroupMigrationUnsupported)
	}
	return fmt.Errorf("%w: existing private inspection supervisor requires explicit migration", grouprecord.ErrGroupMigrationRequired)
}
