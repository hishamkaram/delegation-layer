package infrastructurehost

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartfence"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartpurpose"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartreport"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ValidateEstablishment is shared by outside and resident-produced callbacks.
// It observes the control journal; it does not grant Start or erase its fence.
func (Host) ValidateEstablishment(ctx context.Context, target *taskdir.Store, initial infrastartup.InitialOperation) error {
	return restartfence.Validate(ctx, target, initial)
}

func (h Host) PrepareRuntimeRestart(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, from infrastartup.StartupReference, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	// The already-admitted server goroutine owns canonical work and cleanup.
	// Observation expiry must not replace its live same-owner restart with an
	// async retained-worker failure that retires the sole daemon waiter.
	return h.prepareRuntimeRestart(ctx, operation, selected.Clone(), from, guards, wait)
}

func (h Host) prepareRuntimeRestart(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, from infrastartup.StartupReference, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (disposition infradisposition.Disposition, report infrarestart.RuntimeRestartReport, resultErr error) {
	preparation, err := h.openPreparation(ctx, operation, selected, guards, wait)
	defer func() {
		if report.Phase == infrarestart.RuntimeRestartReady {
			disposition = preparation.disposition()
		}
		resultErr = preparation.close(resultErr)
	}()
	if err != nil {
		return disposition, report, err
	}
	reference := infrarestart.RuntimeRestartReference{RootID: preparation.store.RootID, Startup: from}
	current, original, err := restartpurpose.Role(operation, reference)
	if err != nil {
		return disposition, report, err
	}
	if !original {
		if err = operation.Intent().Inputs.Context.ValidateContext(selected, preparation.store.Root, preparation.store.RootID); err != nil {
			return disposition, report, err
		}
	}
	if err = preparation.bindRuntimeRestart(operation, reference, current, guards); err != nil {
		return disposition, report, err
	}
	token, err := infrarestart.FormatRuntimeRestartReference(reference)
	if err != nil {
		return disposition, report, err
	}
	successor, err := infrarestart.FormatRuntimeRestartReference(current)
	if err != nil {
		return disposition, report, err
	}
	var observed restartstate.PrivateRuntimeRestartObservation
	resultErr = pueue.WithExistingBootstrapLockContext(ctx, preparation.store.Root, func(locked context.Context) error {
		var callErr error
		observed, callErr = preparation.runtimeRestartLocked(locked, restartstate.RuntimeRestartReference(token), restartstate.RuntimeRestartReference(successor), original)
		return callErr
	})
	if observed.Successor != "" && observed.Successor != restartstate.RuntimeRestartReference(successor) {
		// A replacement may still be reconciling the failed resident's accepted
		// daemon. Its non-OK reply cannot claim that historical owner as itself.
		if resultErr == nil {
			resultErr = infraorigin.ErrIdentity
		}
		return disposition, infrarestart.RuntimeRestartReport{}, resultErr
	}
	report, err = restartreport.Project(observed, reference)
	return disposition, report, errors.Join(resultErr, err)
}

func (o *infrastructurePreparationOwner) runtimeRestartLocked(ctx context.Context, from, successor restartstate.RuntimeRestartReference, original bool) (observed restartstate.PrivateRuntimeRestartObservation, resultErr error) {
	client, err := pueue.PrepareRuntimeRestartWithLock(ctx, o.store.Root, from, o.options)
	defer func() { resultErr = supervisorprivateadmission.ClosePrivateAdmissionTransition(client, resultErr) }()
	if err != nil {
		return observed, err
	}
	observed, err = client.QuiesceForRuntimeRestart(ctx, o.store.Root, from)
	alreadyReady := observed.Phase == restartstate.RuntimeRestartReady
	if err == nil && !original {
		observed, err = client.StartRuntimeRestartSuccessor(ctx, o.store.Root, from, successor)
	}
	if err == nil && observed.Phase == restartstate.RuntimeRestartReady && !alreadyReady {
		o.observation.RecordReady()
	}
	return observed, err
}

func (o *infrastructurePreparationOwner) bindRuntimeRestart(operation infrastructure.Operation, from, current infrarestart.RuntimeRestartReference, guards infrastructure.ResidentGuards) error {
	policy := o.options.PrivateRuntimeRestartAuthorizer
	if policy == nil {
		return restartstate.ErrPrivateRuntimeRestartAuthorization
	}
	o.options.PrivateRuntimeRestartAuthorizer = func(ctx context.Context, root string, token restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		reference, err := infrarestart.ParseRuntimeRestartReference(string(token))
		if err != nil || reference != from || root != o.store.Root {
			return prooferr.Classify(infraorigin.ErrIdentity, err)
		}
		if _, _, err = restartpurpose.Role(operation, reference); err != nil {
			return err
		}
		return policy(ctx, root, token, binding, jobs)
	}
	purpose := restartpurpose.New(operation, from, current)
	check := purpose.AuthorizeSuccessor
	o.options.PrivateRuntimeRestartSuccessorAuthorizer = func(ctx context.Context, root string, previous, successor restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) error {
		return guards.GuardPrivateGenerationCommit(ctx, root, func() error { return check(ctx, root, previous, successor, binding) })
	}
	o.options.PrivateRuntimeRestartRetirementAuthorizer = func(ctx context.Context, root string, previous, retiring, replacement restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) error {
		return guards.GuardPrivateGenerationCommit(ctx, root, func() error {
			return purpose.AuthorizeRetirement(ctx, root, previous, retiring, replacement, binding)
		})
	}
	fromToken, err := infrarestart.FormatRuntimeRestartReference(from)
	if err != nil {
		return err
	}
	currentToken, err := infrarestart.FormatRuntimeRestartReference(current)
	if err != nil {
		return err
	}
	o.options.DaemonStartGuard = runtimeRestartStartGuard{guard: o.options.DaemonStartGuard, check: func(ctx context.Context, root string) error {
		binding, found, err := bindingrecord.Read(root)
		if err != nil || !found {
			return prooferr.Classify(queueprotocol.ErrBinding, err)
		}
		return check(ctx, root, restartstate.RuntimeRestartReference(fromToken), restartstate.RuntimeRestartReference(currentToken), binding)
	}}
	return nil
}

type runtimeRestartStartGuard struct {
	guard infraobservation.DaemonStartGuard
	check func(context.Context, string) error
}

func (g runtimeRestartStartGuard) GuardDaemonStart(ctx context.Context, root string, start func() error) error {
	return g.guard.GuardDaemonStart(ctx, root, func() error {
		if err := g.check(ctx, root); err != nil {
			return err
		}
		return start()
	})
}

func (h Host) ObserveRuntimeRestartCustody(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, wait infrastructure.DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error) {
	if ctx == nil || wait == nil {
		return infrarestart.RuntimeRestartCustodyUnknown, os.ErrInvalid
	}
	if err := operation.Validate(); err != nil {
		return infrarestart.RuntimeRestartCustodyUnknown, err
	}
	inputs := operation.Intent().Inputs
	if err := inputs.Context.ValidateContext(selected, inputs.Root, inputs.RootID); err != nil {
		return infrarestart.RuntimeRestartCustodyUnknown, err
	}
	options := hostoptions.Supervisor(operation.Artifacts(), selected, h.callbacks)
	before, err := pueue.ObservePrivateExecutionTarget(ctx, inputs.Root, options)
	if err != nil {
		return infrarestart.RuntimeRestartCustodyUnknown, err
	}
	custody, custodyErr := restartcustody.Observe(ctx, inputs.Root, before, wait)
	after, err := pueue.ObservePrivateExecutionTarget(ctx, inputs.Root, options)
	if err != nil {
		return infrarestart.RuntimeRestartCustodyUnknown, errors.Join(custodyErr, err)
	}
	if err = restartcustody.Compare(before, after); err != nil {
		return infrarestart.RuntimeRestartCustodyUnknown, errors.Join(custodyErr, err)
	}
	return custody, custodyErr
}
