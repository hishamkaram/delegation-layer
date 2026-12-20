package infrastructurehost

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/outsidehost"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/routingpin"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartreport"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restarthistory"

	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RestartOwn preserves the caller-known original reference across every phase.
// The control journal owns daemon transitions; infrastructure owns election,
// exact original-owner closure and each actual Start/Wait. This route owns only
// borrowed readers and parent startup handles, never a task/execution state.
func (r Routing) RestartOwn(ctx context.Context, target *taskdir.Store, selected infralaunch.LaunchContext, from infrarestart.RuntimeRestartReference) (disposition infradisposition.Disposition, report infrarestart.RuntimeRestartReport, resultErr error) {
	pin, selection, err := r.selectRuntimeRestart(ctx, target, selected, from)
	if err != nil {
		return disposition, report, err
	}
	resources := &infrastructureRoutingResources{target: target}
	defer func() { resultErr = resources.finish(resultErr) }()
	resources.reader, err = taskdir.OpenReadOnlyStoreContext(ctx, target.Root, predicate.Default())
	if err != nil {
		return disposition, report, err
	}
	if err = routingpin.Require(ctx, resources.reader, pin); err != nil {
		return disposition, report, err
	}
	if err = restarthistory.ValidateRuntimeRestartReference(ctx, resources.reader, from); err != nil {
		return disposition, report, err
	}
	route := runtimeRestartRoute{routing: r, resources: resources, pin: pin, selection: selection, from: from}
	outcome, err := route.run(ctx)
	return outcome.Disposition, outcome.RuntimeRestart, errors.Join(err, routingpin.Require(ctx, resources.reader, pin))
}

func (r Routing) selectRuntimeRestart(ctx context.Context, target *taskdir.Store, selected infralaunch.LaunchContext, from infrarestart.RuntimeRestartReference) (taskdir.RootPin, infrastructureRoutingSelection, error) {
	if ctx == nil || target == nil {
		return taskdir.RootPin{}, infrastructureRoutingSelection{}, os.ErrInvalid
	}
	if _, finite := ctx.Deadline(); !finite {
		return taskdir.RootPin{}, infrastructureRoutingSelection{}, os.ErrInvalid
	}
	if r.invocation == nil {
		return taskdir.RootPin{}, infrastructureRoutingSelection{}, infraorigin.ErrIdentity
	}
	if r.invocation.err != nil {
		return taskdir.RootPin{}, infrastructureRoutingSelection{}, r.invocation.err
	}
	if _, nested := r.invocation.source.Origin(); nested {
		return taskdir.RootPin{}, infrastructureRoutingSelection{}, infraprotocol.ErrOwnerRequest
	}
	if err := from.Validate(); err != nil {
		return taskdir.RootPin{}, infrastructureRoutingSelection{}, err
	}
	pin, err := target.PinRootContext(ctx)
	if err != nil {
		return pin, infrastructureRoutingSelection{}, err
	}
	if pin.RootID() != from.RootID {
		return pin, infrastructureRoutingSelection{}, infraorigin.ErrIdentity
	}
	selection, _, err := r.selectPreparation(ctx, pin, selected, infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: from.Startup})
	return pin, selection, err
}

type runtimeRestartRoute struct {
	routing   Routing
	resources *infrastructureRoutingResources
	pin       taskdir.RootPin
	selection infrastructureRoutingSelection
	from      infrarestart.RuntimeRestartReference
}

func (r runtimeRestartRoute) run(ctx context.Context) (infrapreparation.PreparationOutcome, error) {
	token, err := infrarestart.FormatRuntimeRestartReference(r.from)
	if err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	observed, err := restartview.Observe(ctx, r.pin.Root(), restartstate.RuntimeRestartReference(token))
	if err != nil {
		if !prooferr.AllErrorCauses(err, func(cause error) bool {
			return errors.Is(cause, restartstate.ErrPrivateRuntimeRestartReferenceNotRetained)
		}) {
			return infrapreparation.PreparationOutcome{}, err
		}
		return r.begin(ctx, err)
	}
	report, err := restartreport.Project(observed, r.from)
	if err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	outcome := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationPending, RuntimeRestart: report}
	if report.Phase == infrarestart.RuntimeRestartReady {
		if _, err = restarthistory.ReadRuntimeRestartSuccessorContext(ctx, r.resources.reader, r.from, infrarestart.RuntimeRestartReference{RootID: r.from.RootID, Startup: report.Successor}); err != nil {
			return infrapreparation.PreparationOutcome{}, err
		}
		outcome.Condition, outcome.Startup = infradisposition.PreparationOK, report.Successor
		return outcome, nil
	}
	if report.Successor != (infrastartup.StartupReference{}) {
		return r.resumeSuccessor(ctx, outcome, observed.SuccessorBirthRecorded)
	}
	return r.resumeOriginal(ctx, outcome)
}

func (r runtimeRestartRoute) resumeSuccessor(ctx context.Context, outcome infrapreparation.PreparationOutcome, birthRecorded bool) (infrapreparation.PreparationOutcome, error) {
	successor := outcome.RuntimeRestart.Successor
	selected, err := restarthistory.ReadRuntimeRestartSuccessorContext(ctx, r.resources.reader, r.from, infrarestart.RuntimeRestartReference{RootID: r.from.RootID, Startup: successor})
	if err != nil || selected != r.selection.reference {
		return outcome, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	closed, err := ownerstatus.ObserveOwnerProcessClosed(ctx, r.resources.reader, successor)
	if err != nil && !lockcontention.Only(err) {
		return outcome, err
	}
	if err == nil && closed.State == ownerstatus.OwnerServingReleased && closed.Startup == successor {
		if closed.ProcessClosure == ownerstatus.OwnerProcessPending {
			closed, err = r.waitReleasedSuccessor(ctx, successor)
			if err != nil {
				return outcome, err
			}
		}
		if closed.ProcessClosure == ownerstatus.OwnerProcessClosed {
			if !birthRecorded {
				return outcome, &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_birth_unknown", Err: errors.Join(restartstate.ErrPrivateRuntimeRestartPending, queueprotocol.ErrUnknown)}
			}
			return r.establishSuccessor(ctx, outcome)
		}
	}
	prepared, contactErr := r.contact(ctx, successor)
	if prepared.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) {
		prepared = outcome
	}
	return prepared, contactErr
}

func (r runtimeRestartRoute) waitReleasedSuccessor(ctx context.Context, successor infrastartup.StartupReference) (ownerstatus.OwnerStopResult, error) {
	closed, err := ownerstatus.WaitOwnerProcessClosed(ctx, r.resources.reader, successor)
	if err == nil {
		return closed, nil
	}
	if prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled)
	}) {
		return closed, &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_owner_pending", Err: prooferr.Classify(restartstate.ErrPrivateRuntimeRestartPending, err)}
	}
	return closed, err
}

func (r runtimeRestartRoute) begin(ctx context.Context, missing error) (infrapreparation.PreparationOutcome, error) {
	pending, err := restartview.Pending(ctx, r.pin.Root())
	if err != nil || pending {
		return infrapreparation.PreparationOutcome{}, errors.Join(missing, err)
	}
	// A new shutdown needs an available replacement installation. This
	// read-only check is no future guarantee and never gates retained retries.
	if _, err = installedrunner.ResolveRunner("", r.routing.defaultRunner); err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	owner, err := infraclient.ProbeOwner(ctx, r.resources.reader)
	if err != nil || owner != r.from.Startup {
		return infrapreparation.PreparationOutcome{}, errors.Join(infraprotocol.ErrOwnerRequest, err)
	}
	if err = r.requireRestartCustody(ctx, owner); err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	outcome, err := r.contact(ctx, owner)
	if err != nil || outcome.RuntimeRestart.Phase != infrarestart.RuntimeRestartDaemonClosed {
		return outcome, err
	}
	return r.replaceOriginal(ctx, outcome)
}

// requireRestartCustody refuses a fresh restart before staging or mutating
// contact when the serving resident reports custody unavailable, including an
// absent daemon or a resident without released-predecessor qualification. The
// resident's own capture remains authoritative for races; retained restarts
// never pass through this gate.
func (r runtimeRestartRoute) requireRestartCustody(ctx context.Context, owner infrastartup.StartupReference) error {
	observed, err := infraclient.ReadRuntimeRestartPreflight(ctx, r.resources.reader, owner)
	if err != nil {
		return err
	}
	return restartcustody.Require(observed, r.from)
}

func (r runtimeRestartRoute) resumeOriginal(ctx context.Context, outcome infrapreparation.PreparationOutcome) (infrapreparation.PreparationOutcome, error) {
	closed, err := ownerstatus.ObserveOwnerProcessClosed(ctx, r.resources.reader, r.from.Startup)
	if err != nil && !lockcontention.Only(err) {
		return outcome, err
	}
	if err == nil && closed.State == ownerstatus.OwnerServingReleased {
		if closed.ProcessClosure == ownerstatus.OwnerProcessClosed {
			return r.establishSuccessor(ctx, outcome)
		}
		if outcome.RuntimeRestart.Phase != infrarestart.RuntimeRestartDaemonClosed {
			// A retired sole waiter cannot receive the pending shutdown RPC.
			// An outside recovery resident may finish that same recorded daemon;
			// its Start guard still refuses until the original process is closed.
			return r.establishSuccessor(ctx, outcome)
		}
		if _, waitErr := ownerstatus.WaitOwnerProcessClosed(ctx, r.resources.reader, r.from.Startup); waitErr != nil {
			return outcome, waitErr
		}
		return r.establishSuccessor(ctx, outcome)
	}
	if outcome.RuntimeRestart.Phase == infrarestart.RuntimeRestartDaemonClosed {
		return r.replaceOriginal(ctx, outcome)
	}
	prepared, err := r.contact(ctx, r.from.Startup)
	if err != nil || prepared.RuntimeRestart.Phase != infrarestart.RuntimeRestartDaemonClosed {
		return prepared, err
	}
	return r.replaceOriginal(ctx, prepared)
}

func (r runtimeRestartRoute) replaceOriginal(ctx context.Context, outcome infrapreparation.PreparationOutcome) (infrapreparation.PreparationOutcome, error) {
	released, err := ownershutdown.StopOwnerServingAt(ctx, r.resources.reader, r.from.Startup)
	if err != nil {
		return outcome, err
	}
	if released.State != ownerstatus.OwnerServingReleased || released.Startup != r.from.Startup {
		return outcome, infraprotocol.ErrOwnerBusy
	}
	if _, err = ownerstatus.WaitOwnerProcessClosed(ctx, r.resources.reader, r.from.Startup); err != nil {
		return outcome, err
	}
	return r.establishSuccessor(ctx, outcome)
}

func (r runtimeRestartRoute) establishSuccessor(ctx context.Context, previous infrapreparation.PreparationOutcome) (infrapreparation.PreparationOutcome, error) {
	if err := routingpin.Require(ctx, r.resources.reader, r.pin); err != nil {
		return previous, err
	}
	selection := r.selection
	var err error
	selection.reference, err = infrastructure.StageLaunchContext(ctx, r.resources.target, selection.context)
	if err != nil {
		return previous, err
	}
	established, err := r.routing.establish(ctx, r.resources, r.pin, selection, outsidehost.New(r.routing.defaultRunner, selection.initial))
	if err != nil {
		return previous, err
	}
	if err = established.Validate(); err != nil {
		return previous, err
	}
	prepared, err := r.contact(ctx, established.Owner)
	if prepared.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) {
		prepared = previous
	}
	return prepared, err
}

func (r runtimeRestartRoute) contact(ctx context.Context, expected infrastartup.StartupReference) (infrapreparation.PreparationOutcome, error) {
	if expected != r.from.Startup {
		accepted, err := restarthistory.ReadRuntimeRestartSuccessorContext(ctx, r.resources.reader, r.from, infrarestart.RuntimeRestartReference{RootID: r.from.RootID, Startup: expected})
		if err != nil || accepted != r.selection.reference {
			return infrapreparation.PreparationOutcome{}, prooferr.Classify(infraorigin.ErrIdentity, err)
		}
	}
	selected, err := infrastructure.StageLaunchContext(ctx, r.resources.target, r.selection.context)
	if err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	// Fresh same-From reconciliation never replays the immutable initial result.
	outcome, err := infraclient.RequestBoundPreparation(ctx, r.resources.reader, expected, infrapreparation.PreparationRequest{Operation: r.selection.initial, Context: selected})
	return outcome, errors.Join(preparationfailure.OutcomeError(outcome), err)
}
