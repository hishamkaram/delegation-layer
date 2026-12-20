package predecessorcheck

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"

	"github.com/hishamkaram/delegation-layer/internal/app/predecessor"

	"github.com/hishamkaram/delegation-layer/internal/pueue"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Predecessor(parent context.Context, a commandinput.Values, control func() pueue.Options, registry func() predicate.Registry) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := supervisorview.New("status")
	observation := &predecessor.Observation{Stage: predecessor.PreconditionStage}
	response.SupervisorControl.Upgrade = &supervisorupgrade.Response{OperationID: a.SupervisorUpgradePredecessor, PredecessorObservation: observation}
	var cause error
	defer func() { result, exitCode, resultErr = finishPredecessor(response, observation, cause) }()
	operation, err := upgradestate.ParseUpgradeOperationID(a.SupervisorUpgradePredecessor)
	if err != nil {
		cause = err
		return
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		cause = err
		return
	}
	if parent == nil {
		cause = context.Canceled
		return
	}
	options := control()
	options.WaitForPendingClose = true
	ctx, cancel := supervisortime.ControlContextWithParent(parent, options)
	defer cancel()
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, registry())
	if err != nil {
		cause = err
		return
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			cause = errors.Join(cause, predecessor.ErrCleanup, closeErr)
		}
	}()
	response.RootID = store.RootID
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		cause = err
		return
	}
	cause = pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		upgrade := response.SupervisorControl.Upgrade
		var observeErr error
		upgrade.Mode, upgrade.Phase, observeErr = observation.ObserveLocked(locked, store, pin, operation, options, queuecleanup.New)
		return observeErr
	})
	return
}

func finishPredecessor(response controlresponse.Envelope, observation *predecessor.Observation, cause error) (controlresponse.Envelope, int, error) {
	failureMessage := observation.Finish(cause, time.Now())
	control := response.SupervisorControl
	control.State, control.ActiveWork, control.MigrationReadiness, control.NextAction = "blocked", "unknown", "unknown", "stop_and_report"
	if cause != nil {
		return supervisorview.Cause(response, failureMessage, cause, 1)
	}
	return response, 0, nil
}
