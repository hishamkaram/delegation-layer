package infrastructurehost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/helperrefresh"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/outsidehost"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownercontact"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerendpoint"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/routingpin"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The command owns its immutable invocation capture. Each request owns its
// selected context; canonical root records own the artifacts,
// accepted operation and current owner. No task-selected environment can mint
// an outside starter or replace the original invocation's routing locator.
type Routing struct {
	invocation    *Invocation
	defaultRunner string
}

var _ supervisorconfiguration.OwnerRouting = Routing{}

func (r Routing) EnsurePrivate(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, error) {
	outcome, err := r.prepare(ctx, store, selected, infrastartup.InitialOperation{})
	return outcome.Disposition, err
}

func (r Routing) RecoverSaved(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	outcome, err := r.prepare(ctx, store, selected, infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: source})
	return outcome.Disposition, err
}

func (r Routing) PrepareContinuation(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	outcome, err := r.prepare(ctx, store, selected, infrastartup.InitialOperation{Kind: infrastartup.InitialPrepareContinuation, Source: source})
	return outcome.Disposition, err
}

func (r Routing) MigrateOwn(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	outcome, err := r.prepare(ctx, store, selected, infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn})
	return outcome.Disposition, outcome.Report, err
}

type infrastructureRoutingSelection struct {
	initial   infrastartup.InitialOperation
	context   infralaunch.LaunchContext
	reference infralaunch.LaunchContextReference
	staged    infrastructure.StagedLaunchContext
	owner     infrastartup.StartupReference
	probeErr  error
}

func (r Routing) prepare(ctx context.Context, target *taskdir.Store, selected infralaunch.LaunchContext, initial infrastartup.InitialOperation) (outcome infrapreparation.PreparationOutcome, resultErr error) {
	if ctx == nil || target == nil {
		return outcome, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return outcome, err
	}
	if _, finite := ctx.Deadline(); !finite {
		return outcome, os.ErrInvalid
	}
	if r.invocation == nil {
		return outcome, infraorigin.ErrIdentity
	}
	if r.invocation.err != nil {
		return outcome, r.invocation.err
	}
	var selection infrastructureRoutingSelection
	resources := &infrastructureRoutingResources{target: target}
	defer func() { resultErr = resources.finishPreparation(resultErr, selection.probeErr) }()
	pin, err := target.PinRootContext(ctx)
	if err != nil {
		return outcome, err
	}
	selection, host, err := r.selectPreparation(ctx, pin, selected, initial)
	if err != nil {
		return outcome, err
	}
	resources.reader, err = taskdir.OpenReadOnlyStoreContext(ctx, target.Root, predicate.Default())
	if err != nil {
		return outcome, err
	}
	if err = routingpin.Require(ctx, resources.reader, pin); err != nil {
		return outcome, err
	}
	observed, err := host.Probe(ctx, resources.reader)
	selection.owner, selection.probeErr = observed.Owner, observed.ProbeErr
	if err != nil {
		return outcome, err
	}
	selection.staged, err = infrastructure.StageLaunchContextForEstablishment(ctx, target, selected)
	if err != nil {
		return outcome, err
	}
	selection.reference = selection.staged.Reference()
	established, err := r.establish(ctx, resources, pin, selection, host)
	if err != nil {
		return outcome, err
	}
	if err = established.Validate(); err != nil {
		return outcome, err
	}
	return helperrefresh.Request(ctx, selection.initial, established, infrastructurePreparationContact{
		routing: r, resources: resources, selection: selection,
	})
}

func (r Routing) selectPreparation(ctx context.Context, pin taskdir.RootPin, selected infralaunch.LaunchContext, initial infrastartup.InitialOperation) (infrastructureRoutingSelection, outsidehost.Host, error) {
	if err := initial.Validate(pin.RootID()); err != nil {
		return infrastructureRoutingSelection{}, outsidehost.Host{}, err
	}
	if err := ownerendpoint.Validate(pin.Root()); err != nil {
		return infrastructureRoutingSelection{}, outsidehost.Host{}, err
	}
	digest, err := selected.Digest()
	if err != nil {
		return infrastructureRoutingSelection{}, outsidehost.Host{}, err
	}
	reference := infralaunch.LaunchContextReference{SHA256: digest}
	if err = reference.ValidateContext(selected, pin.Root(), pin.RootID()); err != nil || selected.OS != runtime.GOOS {
		return infrastructureRoutingSelection{}, outsidehost.Host{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if origin, found := r.invocation.source.Origin(); found {
		if origin.Root() == pin.Root() && origin.RootID() != pin.RootID() {
			return infrastructureRoutingSelection{}, outsidehost.Host{}, infraorigin.ErrIdentity
		}
	}
	host := outsidehost.New(r.defaultRunner, initial)
	return infrastructureRoutingSelection{initial: initial, context: selected.Clone(), reference: reference}, host, nil
}

func (r Routing) establish(ctx context.Context, resources *infrastructureRoutingResources, pin taskdir.RootPin, selection infrastructureRoutingSelection, host outsidehost.Host) (infrapreparation.EstablishedOwner, error) {
	if selection.owner != (infrastartup.StartupReference{}) {
		return infrapreparation.EstablishedOwner{Owner: selection.owner}, nil
	}
	origin, found := r.invocation.source.Origin()
	if found {
		if err := origin.ValidateRoot(ctx); err != nil {
			return infrapreparation.EstablishedOwner{}, err
		}
		if origin.Root() == pin.Root() {
			owner, err := infraclient.ProbeOwner(ctx, resources.reader)
			return infrapreparation.EstablishedOwner{Owner: owner}, err
		}
		var err error
		resources.origin, err = taskdir.OpenReadOnlyStoreContext(ctx, origin.Root(), predicate.Default())
		if err != nil {
			return infrapreparation.EstablishedOwner{}, err
		}
		if resources.origin.Root() != origin.Root() || resources.origin.RootID() != origin.RootID() {
			return infrapreparation.EstablishedOwner{}, infraorigin.ErrIdentity
		}
		owner, err := infraclient.ProbeOwner(ctx, resources.origin)
		if err != nil {
			return infrapreparation.EstablishedOwner{}, err
		}
		target, err := infraorigin.NewOrigin(pin.Root(), pin.RootID())
		if err != nil {
			return infrapreparation.EstablishedOwner{}, err
		}
		return infraclient.RequestOtherEstablishment(ctx, resources.origin, owner, target, selection.reference, selection.initial)
	}
	deadline, _ := ctx.Deadline() // prepare requires the caller's finite deadline.
	if established, relayed, err := r.establishInGUISession(ctx, resources.target, pin, selection, host, deadline); relayed {
		return established, err
	}
	var err error
	resources.attempt, err = r.invocation.source.EstablishOutside(ctx, resources.target, infrastructure.EstablishmentRequest{
		Context: selection.context, Initial: selection.initial, Deadline: deadline, Staged: selection.staged,
	}, host)
	return ownercontact.Await(ctx, resources.attempt, err)
}

func NewRouting(invocation *Invocation, defaultRunner string) Routing {
	return Routing{invocation: invocation, defaultRunner: defaultRunner}
}

// This invocation owns parent references only. Closing them cannot stop a
// resident or certify native closure. The caller continues owning target.
type infrastructureRoutingResources struct {
	target  *taskdir.Store
	reader  *taskdir.ReadOnlyStore
	origin  *taskdir.ReadOnlyStore
	attempt *infrastructure.StartupAttempt
}

func (r *infrastructureRoutingResources) finishPreparation(cause, probeErr error) error {
	result := r.finish(cause)
	if result != nil && probeErr != nil {
		return &infrastructureRoutingProbeError{probe: probeErr, cause: result}
	}
	return result
}

// An unselected status probe is diagnostic history. Its cause must not alter
// the pending/uncertain classification of the canonical establishment result.
type infrastructureRoutingProbeError struct {
	probe error
	cause error
}

func (e *infrastructureRoutingProbeError) Error() string {
	return e.cause.Error() + "; initial owner probe: " + e.probe.Error()
}

func (e *infrastructureRoutingProbeError) Unwrap() error { return e.cause }

func (r *infrastructureRoutingResources) finish(cause error) error {
	var cleanupErr error
	if r.attempt != nil {
		cleanupErr = errors.Join(cleanupErr, r.attempt.Close())
	}
	if r.origin != nil {
		cleanupErr = errors.Join(cleanupErr, r.origin.Close())
	}
	if r.reader != nil {
		cleanupErr = errors.Join(cleanupErr, r.reader.Close())
	}
	if cleanupErr != nil {
		return &infrastructureRoutingCleanupError{resources: r, cause: errors.Join(cause, cleanupErr)}
	}
	return cause
}

// Preserve the actual borrowed Store and partial cleanup graph. No automatic
// Close retry or native lifecycle authority is created by this error view.
type infrastructureRoutingCleanupError struct {
	resources *infrastructureRoutingResources
	cause     error
}

func (*infrastructureRoutingCleanupError) Error() string {
	return "infrastructure routing cleanup unresolved"
}

func (e *infrastructureRoutingCleanupError) Unwrap() error { return e.cause }

func (e *infrastructureRoutingCleanupError) AsCleanup(target any) bool {
	return taskdir.MatchStoreCleanup(e, target)
}

func (e *infrastructureRoutingCleanupError) RetainedStore() *taskdir.Store {
	if e == nil || e.resources == nil {
		return nil
	}
	return e.resources.target
}

// This stateless edge borrows the existing invocation's readers and producer.
// Canonical records own selection; no contact result becomes a mutable head.
type infrastructurePreparationContact struct {
	routing   Routing
	resources *infrastructureRoutingResources
	selection infrastructureRoutingSelection
}

func (c infrastructurePreparationContact) ReadArtifacts(ctx context.Context, owner infrastartup.StartupReference) (infrastartup.Artifacts, error) {
	return infraclient.ReadOwnerArtifacts(ctx, c.resources.reader, owner)
}

func (c infrastructurePreparationContact) ReleaseServing(ctx context.Context, owner infrastartup.StartupReference) (ownerstatus.OwnerStopResult, error) {
	if err := c.preflightReplacement(ctx); err != nil {
		return ownerstatus.OwnerStopResult{}, err
	}
	pin, err := c.resources.target.PinRootContext(ctx)
	if err != nil {
		return ownerstatus.OwnerStopResult{}, err
	}
	var released ownerstatus.OwnerStopResult
	// Missing-helper replacement is already a decided mutation. Legacy roots
	// may need the canonical EX provisioned; observation alone never does this.
	err = pueue.WithBootstrapLockContext(ctx, pin.Root(), func(locked context.Context) error {
		current, pinErr := c.resources.target.PinRootContext(locked)
		if pinErr != nil {
			return pinErr
		}
		if !current.Equal(pin) {
			return infraorigin.ErrIdentity
		}
		if pinErr = routingpin.Require(locked, c.resources.reader, pin); pinErr != nil {
			return pinErr
		}
		if _, _, eligibilityErr := ownerrefresh.EligibleWithLock(locked, pin, "", ownerrefresh.Needed); eligibilityErr != nil {
			return eligibilityErr
		}
		var stopErr error
		released, stopErr = ownershutdown.StopOwnerServingAt(locked, c.resources.reader, owner)
		return stopErr
	})
	return released, err
}

func (c infrastructurePreparationContact) preflightReplacement(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, nested := c.routing.invocation.source.Origin(); nested {
		return fmt.Errorf("%w: missing infrastructure helper replacement requires an outside invocation", infraprotocol.ErrOwnerRequest)
	}
	host := outsidehost.New(c.routing.defaultRunner, c.selection.initial)
	if _, err := host.PrepareOutsideRunner(ctx, c.resources.target); err != nil {
		return err
	}
	return ctx.Err()
}

func (c infrastructurePreparationContact) EstablishReplacement(ctx context.Context) (infrapreparation.EstablishedOwner, error) {
	pin, err := c.resources.target.PinRootContext(ctx)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	if err = routingpin.Require(ctx, c.resources.reader, pin); err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	selection := c.selection
	selection.owner = infrastartup.StartupReference{}
	return c.routing.establish(ctx, c.resources, pin, selection, outsidehost.New(c.routing.defaultRunner, selection.initial))
}

func (c infrastructurePreparationContact) Request(ctx context.Context, established infrapreparation.EstablishedOwner) (infrapreparation.PreparationOutcome, error) {
	return infraclient.RequestBoundPreparation(ctx, c.resources.reader, established.Owner, infrapreparation.PreparationRequest{
		Operation: c.selection.initial, Context: c.selection.reference, InitialResultFor: established.InitialResultFor,
	})
}

func (c infrastructurePreparationContact) WaitProcessClosed(ctx context.Context, owner infrastartup.StartupReference) error {
	_, err := ownerstatus.WaitOwnerProcessClosed(ctx, c.resources.reader, owner)
	return err
}

// Upgrade cleanup adds observations while retaining the existing resource owner.
func (r *infrastructureRoutingResources) finishUpgradePreparation(cause, probeErr error) error {
	cleanupErr := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientCleanup, false, r.finish(nil))
	result := errors.Join(cause, cleanupErr)
	if result != nil && probeErr != nil {
		return &infrastructureRoutingProbeError{probe: probeErr, cause: result}
	}
	return result
}
