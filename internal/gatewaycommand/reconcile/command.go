package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcile/rootpin"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcilefailure"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infrarootcontext "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/rootcontext"
	supervisorquiescence "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
)

func Run(ctx context.Context, args input.Arguments, profile string, deps gatewayoptions.Dependencies, response gatewayreply.Response) (gatewayreply.Response, error) {
	if args.ConfirmContext == "" {
		local, err := deps.Client.LocalContext(ctx, profile)
		if err != nil {
			return response, err
		}
		prepared, err := prepareContext(ctx, deps.Predicates, local)
		if err != nil {
			return response, err
		}
		response.RootContext = &prepared.Reconciliation
		response.NextAction = "confirm_root_context_reconciliation"
		if prepared.AlreadyReconciled {
			// The binding is committed; confirming again is never the next step.
			response.NextAction = "run_gateway_doctor"
		}
		return response, nil
	}
	if !args.OfflineConfirmed {
		return response, rootcontext.ErrOfflineCutoverRequired
	}
	err := profilelock.WithProfileLock(ctx, profile, func() error {
		var err error
		response, err = confirmContext(ctx, args, profile, deps, response)
		return err
	})
	if err == nil {
		response.NextAction = "run_gateway_doctor"
	}
	return response, err
}

// Caller holds the existing profile-directory coordination lock throughout.
func confirmContext(ctx context.Context, args input.Arguments, profile string, deps gatewayoptions.Dependencies, response gatewayreply.Response) (gatewayreply.Response, error) {
	inactive, err := deps.Client.RuntimeInactive(ctx, profile)
	if err != nil {
		return response, err
	}
	if !inactive {
		return response, reconcilefailure.ErrRootContextRuntime
	}
	local, err := deps.Client.LocalContext(ctx, profile)
	if err != nil {
		return response, err
	}
	prepared, err := prepareContext(ctx, deps.Predicates, local)
	if err != nil {
		return response, err
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, local.DelegateRoot, deps.Predicates)
	if err != nil {
		return response, reconcilefailure.Native(ctx, err)
	}
	gate := deps.RootContextGate
	if gate == nil {
		gate = rootContextRuntimeGate{store: store, options: pueue.Options{Environment: deps.Environment, ObservationTimeout: 30 * time.Second, WaitForPendingClose: true}}
	}
	if prepared.fromHistory {
		gate = rootContextHistoryGate{runtime: gate, store: store, origin: prepared.Origin}
	}
	confirmed, confirmErr := store.ConfirmRootContextReconciliation(ctx, local.DelegateRootContext, prepared.Origin, args.ConfirmContext, true, gate)
	// A later store-close fault does not erase successful confirmation.
	if confirmErr == nil {
		response.RootContext = &confirmed
	}
	return response, reconcilefailure.Native(ctx, errors.Join(confirmErr, store.Close()))
}

type rootContextPreparation struct {
	rootbinding.Reconciliation
	fromHistory bool
}

func prepareContext(ctx context.Context, registry predicate.Registry, local deviceclient.LocalContextInfo) (result rootContextPreparation, resultErr error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, local.DelegateRoot, registry)
	if err != nil {
		return result, reconcilefailure.Native(ctx, err)
	}
	defer func() { resultErr = reconcilefailure.Native(ctx, errors.Join(resultErr, reader.Close())) }()
	origin, found, err := reader.RootContextOrigin(ctx, local.DelegateRootContext)
	if err != nil {
		return result, err
	}
	if !found {
		result.fromHistory = true
		origin, found, err = infrarootcontext.FindHistoricalRootContext(ctx, reader, local.DelegateRootContext)
	}
	if err != nil {
		return result, err
	}
	if !found {
		return result, reconcilefailure.ErrRootContextHistory
	}
	result.Reconciliation, err = reader.PrepareRootContextReconciliation(ctx, local.DelegateRootContext, origin)
	return result, err
}

// Only a first repair depends on the startup journal. Prove its origin while
// quiescent, then release the journal's maintenance SH before apply takes EX.
type rootContextHistoryGate struct {
	runtime taskdir.RootContextReconciliationGate
	store   *taskdir.Store
	origin  taskrootbinding.RootContextCoordinates
}

func (g rootContextHistoryGate) WithQuiescentRoot(ctx context.Context, pin taskdir.RootPin, apply func(context.Context) error) error {
	return g.runtime.WithQuiescentRoot(ctx, pin, func(locked context.Context) error {
		found, err := infrarootcontext.ProveHistoricalRootContext(locked, g.store, pin, g.origin)
		if err != nil {
			return err
		}
		if !found {
			return reconcilefailure.ErrRootContextHistory
		}
		return apply(locked)
	})
}

// Native's bootstrap owner excludes new queue admission while taskdir's
// nonblocking maintenance EX freezes record writers during the final callback.
// External producers and old binaries are covered by the explicit attestation.
type rootContextRuntimeGate struct {
	store   *taskdir.Store
	options pueue.Options
	// beforePendingClose is a deterministic test seam: it runs after an
	// observation returned with a still-running command and before the client
	// waits for that command. It is nil in production.
	beforePendingClose func()
}

func (g rootContextRuntimeGate) WithQuiescentRoot(ctx context.Context, expected taskdir.RootPin, apply func(context.Context) error) error {
	if g.store == nil || apply == nil || g.store.Root != expected.Root() {
		return task.ErrInvalidPermit
	}
	return pueue.WithExistingBootstrapLockContext(ctx, expected.Root(), func(locked context.Context) error {
		if err := rootpin.Require(locked, g.store, expected); err != nil {
			return err
		}
		if err := g.observeQuiescence(locked); err != nil {
			return err
		}
		if err := apply(locked); err != nil {
			return err
		}
		return rootpin.Require(locked, g.store, expected)
	})
}

func (g rootContextRuntimeGate) observeQuiescence(ctx context.Context) error {
	binding, found, err := bindingrecord.Read(g.store.Root)
	if err != nil {
		return errors.Join(reconcilefailure.ErrRootContextEvidence, err)
	}
	if !found {
		return reconcilefailure.ErrRootContextTransition
	}
	complete, err := generationhistory.Complete(g.store.Root, binding)
	if err != nil {
		if reconcilefailure.TransitionOnly(err) {
			return reconcilefailure.ErrRootContextTransition
		}
		return errors.Join(reconcilefailure.ErrRootContextEvidence, err)
	}
	if !complete {
		return reconcilefailure.ErrRootContextTransition
	}
	return g.observeRuntime(ctx, binding)
}

func (g rootContextRuntimeGate) observeRuntime(ctx context.Context, binding supervisorref.SupervisorRef) error {
	client, err := pueue.BindSaved(ctx, binding, g.options)
	if err != nil {
		bindErr, closeErr := g.closeObservation(ctx, client, err)
		if closeErr == nil && reconcilefailure.CallerInterrupted(ctx, bindErr) {
			return bindErr
		}
		return errors.Join(reconcilefailure.ErrRootContextEvidence, bindErr, closeErr)
	}
	snapshot, observeErr := client.Snapshot(ctx)
	if observeErr == nil {
		observeErr = supervisorquiescence.CheckRuntimeQuiescence(ctx, g.store, binding, snapshot.Jobs)
	}
	observeErr, closeErr := g.closeObservation(ctx, client, observeErr)
	return reconcilefailure.Observation(ctx, errors.Join(observeErr, closeErr))
}

// closeObservation closes the client, which waits for any command the
// observation left running, then lets the Pueue owner decide from the settled
// results whether err records only this command's own interruption. A close
// fault keeps err unchanged, so cleanup faults are never reinterpreted.
func (g rootContextRuntimeGate) closeObservation(ctx context.Context, client *pueue.Client, err error) (error, error) {
	if g.beforePendingClose != nil && errors.Is(err, queueprotocol.ErrInFlight) {
		g.beforePendingClose()
	}
	closeErr := client.CloseAfterPending(err)
	if closeErr != nil {
		return err, closeErr
	}
	return pueue.ReconcileCallerInterruption(ctx, err), nil
}
