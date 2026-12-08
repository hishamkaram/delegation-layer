package infrastructurehost

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var _ supervisor.UpgradeRouting = Routing{}

const UpgradeOwnerRefreshSuccessorStartAccepted = "owner_refresh_successor_start_accepted"

// upgradeOwnerRefresh is the routing decision for the current serving owner.
type upgradeOwnerRefresh int

const (
	// upgradeOwnerKeep contacts the current owner without retirement.
	upgradeOwnerKeep upgradeOwnerRefresh = iota
	// upgradeOwnerRefreshExplicit is an explicit request while the owner
	// already runs the selected runner; retirement gains no helper.
	upgradeOwnerRefreshExplicit
	// upgradeOwnerRefreshNeeded replaces a missing or different helper.
	upgradeOwnerRefreshNeeded
)

// upgradeRefreshRetires decides whether a refresh may retire the serving
// owner. An unfinished accepted Start always refuses because that owner may be
// its sole Wait. During a recorded completion tail the owner that started the
// successor still holds its Wait; an explicit refresh that gains no helper
// keeps it, so the same owner finishes the tail and restart custody stays with
// the serving resident. A needed helper replacement remains allowed there.
func upgradeRefreshRetires(stage pueue.PrivateUpgradeMigrationStage, refresh upgradeOwnerRefresh) (bool, error) {
	switch {
	case stage == pueue.PrivateUpgradeMigrationSuccessorStartAccepted:
		return false, &pueue.PrivateUpgradeError{ReasonCode: UpgradeOwnerRefreshSuccessorStartAccepted, Err: pueue.ErrPrivateUpgradePending}
	case refresh == upgradeOwnerKeep:
		return false, nil
	case stage == pueue.PrivateUpgradeMigrationCompletionRecorded && refresh == upgradeOwnerRefreshExplicit:
		return false, nil
	default:
		return true, nil
	}
}

// UpgradeOwn stages one context and performs one authenticated v5 exchange.
// Any helper replacement precedes v5 contact and requires positive legacy
// authentication; an EOF or timeout from v5 never grants fallback authority.
func (r Routing) UpgradeOwn(ctx context.Context, target *taskdir.Store, selected infrastructure.LaunchContext, request infrastructure.UpgradeRequest, explicitRefresh bool) (outcome infrastructure.UpgradeOutcome, resultErr error) {
	step := infrastructure.UpgradeClientRecords
	preparing := true
	defer func() {
		if preparing {
			resultErr = infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, step, false, resultErr)
		}
	}()
	if err := r.validateUpgradeInvocation(ctx, target); err != nil {
		return outcome, err
	}
	pin, err := target.PinRootContext(ctx)
	if err != nil {
		return outcome, err
	}
	if request.Action == infrastructure.UpgradeComplete {
		observed, done, observeErr := observeUpgradeCompletion(ctx, pin, request.OperationID)
		if done || observeErr != nil {
			return upgradeOutcome(observed, observeErr)
		}
	}
	selection, host, err := r.selectPreparation(ctx, pin, selected, infrastructure.InitialOperation{Kind: infrastructure.InitialUpgradePreflight})
	if err != nil {
		return outcome, err
	}
	// All executable/context validation precedes serving release or staging.
	currentRunner, err := host.PrepareOutsideRunner(ctx, target)
	if err != nil {
		return outcome, err
	}
	resources := &infrastructureRoutingResources{target: target}
	defer func() {
		if preparing {
			resultErr = infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, step, false, resultErr)
		}
		resultErr = resources.finishUpgradePreparation(resultErr, selection.probeErr)
	}()
	resources.reader, err = taskdir.OpenReadOnlyStoreContext(ctx, target.Root, predicate.Default())
	if err != nil {
		return outcome, err
	}
	if err = requireInfrastructureRoutingPin(ctx, resources.reader, pin); err != nil {
		return outcome, err
	}
	step = infrastructure.UpgradeClientOwnerProbe
	owner, refresh, err := observeUpgradeOwner(ctx, resources.reader, currentRunner, explicitRefresh)
	selection.owner, selection.probeErr = owner.owner, owner.probeErr
	if err != nil {
		return outcome, err
	}
	step = infrastructure.UpgradeClientContextStage
	selection.reference, err = infrastructure.StageLaunchContext(ctx, target, selected)
	if err != nil {
		return outcome, err
	}
	request.Context = selection.reference
	contact := infrastructurePreparationContact{routing: r, resources: resources, selection: selection}
	preparing = false
	return contact.requestUpgrade(ctx, pin, request, refresh)
}

func (c infrastructurePreparationContact) requestUpgrade(ctx context.Context, pin taskdir.RootPin, request infrastructure.UpgradeRequest, refresh upgradeOwnerRefresh) (infrastructure.UpgradeOutcome, error) {
	if request.Action == infrastructure.UpgradeReadyCurrent {
		// ReadyCurrent must reach its resident fence before any retirement.
		refresh = upgradeOwnerKeep
	}
	owner := c.selection.owner
	if owner != (infrastructure.StartupReference{}) && refresh != upgradeOwnerKeep {
		var operation infrastructure.UpgradeOperationID
		if request.Action == infrastructure.UpgradeComplete {
			operation = request.OperationID
		}
		observed, released, terminal, releaseErr := releaseUpgradeOwnerRefreshServing(ctx, c.resources.reader, pin, operation, owner, refresh)
		if terminal {
			return upgradeOutcome(observed, infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientServingRelease, false, releaseErr))
		}
		if releaseErr != nil {
			outcome := infrastructure.UpgradeOutcome{Condition: infrastructure.UpgradeBusy, Preflight: infrastructure.UpgradePreflight{State: infrastructure.UpgradePreflightPending}, ReasonCode: "owner_refresh_busy"}
			return normalizeUpgradeContact(outcome, infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientServingRelease, false, releaseErr))
		}
		if released {
			owner = infrastructure.StartupReference{}
		}
	}
	established := infrastructure.EstablishedOwner{Owner: owner}
	if owner == (infrastructure.StartupReference{}) {
		var err error
		established, err = c.EstablishReplacement(ctx)
		if err != nil {
			return infrastructure.UpgradeOutcome{}, infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientEstablishment, false, err)
		}
	}
	if err := established.Validate(); err != nil {
		return infrastructure.UpgradeOutcome{}, infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientEstablishment, false, err)
	}
	if request.Action == infrastructure.UpgradeStatus {
		preflight, err := infrastructure.ProbeBoundUpgrade(ctx, c.resources.reader, established.Owner)
		condition := infrastructure.UpgradeOK
		if preflight.State == infrastructure.UpgradePreflightPending {
			condition = infrastructure.UpgradePending
		}
		return normalizeUpgradeContact(infrastructure.UpgradeOutcome{Condition: condition, Preflight: preflight}, err)
	}
	outcome, err := infrastructure.RequestBoundUpgrade(ctx, c.resources.reader, established.Owner, request)
	return normalizeUpgradeContact(outcome, err)
}

// Retirement policy stays outside canonical control. Eligibility and serving
// release share bootstrap EX; establishment and v5 contact happen after unlock.
// An exact completed operation replays before inspecting any current Start.
// released reports whether the owner's serving was actually released; a kept
// owner remains the contact for this request.
func releaseUpgradeOwnerRefreshServing(ctx context.Context, reader *taskdir.ReadOnlyStore, pin taskdir.RootPin, operation infrastructure.UpgradeOperationID, owner infrastructure.StartupReference, refresh upgradeOwnerRefresh) (observed pueue.PrivateUpgradeObservation, released, terminal bool, resultErr error) {
	terminal = true
	resultErr = pueue.WithExistingBootstrapLockContext(ctx, reader.Root(), func(locked context.Context) error {
		if err := requireInfrastructureRoutingPin(locked, reader, pin); err != nil {
			return err
		}
		if operation != "" {
			var done bool
			var err error
			observed, done, err = observeUpgradeCompletion(locked, pin, operation)
			if done || err != nil {
				return err
			}
		}
		var retire bool
		var err error
		observed, retire, err = observeUpgradeOwnerRefreshEligibilityWithLock(locked, pin, operation, refresh)
		if err != nil {
			return err
		}
		terminal = false
		if !retire {
			return nil
		}
		if err = releaseUpgradeServing(locked, reader, owner); err != nil {
			return err
		}
		released = true
		return nil
	})
	return observed, released, terminal, resultErr
}

// Canonical control owns accepted Start, including unknown birth. Apphost owns
// retirement policy; both refresh callers already hold the actual bootstrap EX.
func observeUpgradeOwnerRefreshEligibilityWithLock(ctx context.Context, pin taskdir.RootPin, operation infrastructure.UpgradeOperationID, refresh upgradeOwnerRefresh) (pueue.PrivateUpgradeObservation, bool, error) {
	observed, stage, err := pueue.ObservePrivateUpgradeStartStageWithLock(ctx, pin, pueue.UpgradeOperationID(operation))
	if err != nil {
		return observed, false, err
	}
	retire, err := upgradeRefreshRetires(stage, refresh)
	return observed, retire, err
}

// Only an authenticated typed response and its identical pending marker may
// be normalized. Transport, cleanup, cancellation and independent faults retain
// their complete graph, even alongside a valid pending observation.
func normalizeUpgradeContact(outcome infrastructure.UpgradeOutcome, cause error) (infrastructure.UpgradeOutcome, error) {
	if cause == nil {
		return outcome, nil
	}
	marker := infrastructure.ErrOwnerPending
	if outcome.Condition == infrastructure.UpgradeBusy {
		marker = infrastructure.ErrOwnerBusy
	}
	if (outcome.Condition == infrastructure.UpgradePending || outcome.Condition == infrastructure.UpgradeBusy) && !infrastructureRoutingRetainsCleanup(cause) && !taskdir.CleanupFault(cause) && task.AllErrorCauses(cause, func(err error) bool { return errors.Is(err, marker) }) {
		return outcome, nil
	}
	return outcome, cause
}

func upgradeOwnerRefreshRequired(ctx context.Context, reader *taskdir.ReadOnlyStore, owner infrastructure.StartupReference, currentRunner string, explicit bool) (upgradeOwnerRefresh, error) {
	artifacts, err := infrastructure.ReadOwnerArtifacts(ctx, reader, owner)
	if err != nil {
		return upgradeOwnerKeep, err
	}
	selected, err := installation.ResolveRunner(artifacts.Runner, "")
	if errors.Is(err, os.ErrNotExist) {
		return upgradeOwnerRefreshNeeded, nil
	}
	if err != nil {
		return upgradeOwnerKeep, err
	}
	switch {
	case selected != currentRunner:
		return upgradeOwnerRefreshNeeded, nil
	case explicit:
		return upgradeOwnerRefreshExplicit, nil
	default:
		return upgradeOwnerKeep, nil
	}
}

func (r Routing) validateUpgradeInvocation(ctx context.Context, target *taskdir.Store) error {
	if target == nil {
		return os.ErrInvalid
	}
	return r.invocation.ValidateUpgrade(ctx)
}

func observeUpgradeOwner(ctx context.Context, reader *taskdir.ReadOnlyStore, currentRunner string, explicitRefresh bool) (infrastructureOwnerObservation, upgradeOwnerRefresh, error) {
	owner, probeErr := infrastructure.ProbeOwner(ctx, reader)
	if probeErr != nil {
		if explicitRefresh || infrastructureRoutingRetainsCleanup(probeErr) {
			return infrastructureOwnerObservation{}, upgradeOwnerKeep, probeErr
		}
		return infrastructureOwnerObservation{probeErr: probeErr}, upgradeOwnerKeep, nil
	}
	required, err := upgradeOwnerRefreshRequired(ctx, reader, owner, currentRunner, explicitRefresh)
	return infrastructureOwnerObservation{owner: owner}, required, err
}

func releaseUpgradeServing(ctx context.Context, reader *taskdir.ReadOnlyStore, owner infrastructure.StartupReference) error {
	released, err := infrastructure.StopOwnerServingAt(ctx, reader, owner)
	if err != nil {
		return err
	}
	if released.Startup != owner {
		return infrastructure.ErrIdentity
	}
	if released.State != infrastructure.OwnerServingReleased {
		return infrastructure.ErrOwnerBusy
	}
	return nil
}

// Upgrade cleanup adds observations while retaining the existing resource owner.
func (r *infrastructureRoutingResources) finishUpgradePreparation(cause, probeErr error) error {
	cleanupErr := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientCleanup, false, r.finish(nil))
	result := errors.Join(cause, cleanupErr)
	if result != nil && probeErr != nil {
		return &infrastructureRoutingProbeError{probe: probeErr, cause: result}
	}
	return result
}
