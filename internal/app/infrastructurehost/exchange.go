package infrastructurehost

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/routingpin"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgradereplay"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var _ supervisorcontrol.UpgradeRouting = Routing{}

// UpgradeOwn stages one context and performs one authenticated v5 exchange.
// Any helper replacement precedes v5 contact and requires positive legacy
// authentication; an EOF or timeout from v5 never grants fallback authority.
func (r Routing) UpgradeOwn(ctx context.Context, target *taskdir.Store, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, explicitRefresh bool) (outcome infraupgrade.UpgradeOutcome, resultErr error) {
	step := infraupgrade.UpgradeClientRecords
	preparing := true
	defer func() {
		if preparing {
			resultErr = infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, step, false, resultErr)
		}
	}()
	if err := r.validateUpgradeInvocation(ctx, target); err != nil {
		return outcome, err
	}
	pin, err := target.PinRootContext(ctx)
	if err != nil {
		return outcome, err
	}
	if request.Action == infraupgrade.UpgradeComplete || request.Action == infraupgrade.UpgradeAbandon {
		observed, done, observeErr := upgradereplay.Exact(ctx, pin, request)
		if done || observeErr != nil {
			return upgraderesult.Project(observed, observeErr)
		}
	}
	selection, host, err := r.selectPreparation(ctx, pin, selected, infrastartup.InitialOperation{Kind: infrastartup.InitialUpgradePreflight})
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
			resultErr = infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, step, false, resultErr)
		}
		resultErr = resources.finishUpgradePreparation(resultErr, selection.probeErr)
	}()
	resources.reader, err = taskdir.OpenReadOnlyStoreContext(ctx, target.Root, predicate.Default())
	if err != nil {
		return outcome, err
	}
	if err = routingpin.Require(ctx, resources.reader, pin); err != nil {
		return outcome, err
	}
	step = infraupgrade.UpgradeClientOwnerProbe
	owner, refresh, err := ownerrefresh.Observe(ctx, resources.reader, currentRunner, explicitRefresh)
	selection.owner, selection.probeErr = owner.Owner, owner.ProbeErr
	if err != nil {
		return outcome, err
	}
	step = infraupgrade.UpgradeClientContextStage
	selection.reference, err = infrastructure.StageLaunchContext(ctx, target, selected)
	if err != nil {
		return outcome, err
	}
	request.Context = selection.reference
	contact := infrastructurePreparationContact{routing: r, resources: resources, selection: selection}
	preparing = false
	return contact.requestUpgrade(ctx, pin, request, refresh)
}

func (c infrastructurePreparationContact) requestUpgrade(ctx context.Context, pin taskdir.RootPin, request infraupgrade.UpgradeRequest, refresh ownerrefresh.Decision) (infraupgrade.UpgradeOutcome, error) {
	if request.Action == infraupgrade.UpgradeReadyCurrent || request.Action.Coordination() {
		// ReadyCurrent must reach its resident fence before any retirement.
		refresh = ownerrefresh.Keep
	}
	owner := c.selection.owner
	if owner != (infrastartup.StartupReference{}) && refresh != ownerrefresh.Keep {
		var operation infraupgrade.UpgradeOperationID
		if request.Action == infraupgrade.UpgradeComplete {
			operation = request.OperationID
		}
		observed, released, terminal, releaseErr := ownerrefresh.Release(ctx, c.resources.reader, pin, operation, owner, refresh)
		if terminal {
			return upgraderesult.Project(observed, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientServingRelease, false, releaseErr))
		}
		if releaseErr != nil {
			outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeBusy, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending}, ReasonCode: "owner_refresh_busy"}
			return upgraderesult.NormalizeContact(outcome, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientServingRelease, false, releaseErr))
		}
		if released {
			owner = infrastartup.StartupReference{}
		}
	}
	established := infrapreparation.EstablishedOwner{Owner: owner}
	if owner == (infrastartup.StartupReference{}) {
		var err error
		established, err = c.EstablishReplacement(ctx)
		if err != nil {
			return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientEstablishment, false, err)
		}
	}
	if err := established.Validate(); err != nil {
		return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientEstablishment, false, err)
	}
	if request.Action == infraupgrade.UpgradeStatus {
		preflight, err := infraclient.ProbeBoundUpgrade(ctx, c.resources.reader, established.Owner)
		condition := infraupgrade.UpgradeOK
		if preflight.State == infraupgrade.UpgradePreflightPending {
			condition = infraupgrade.UpgradePending
		}
		return upgraderesult.NormalizeContact(infraupgrade.UpgradeOutcome{Condition: condition, Preflight: preflight}, err)
	}
	outcome, err := infraclient.RequestBoundUpgrade(ctx, c.resources.reader, established.Owner, request)
	return upgraderesult.NormalizeContact(outcome, err)
}

func (r Routing) validateUpgradeInvocation(ctx context.Context, target *taskdir.Store) error {
	if target == nil {
		return os.ErrInvalid
	}
	return r.invocation.ValidateUpgrade(ctx)
}
