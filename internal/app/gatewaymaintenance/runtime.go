package gatewaymaintenance

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Runtime struct {
	Invocation *infrastructurehost.Invocation
	Upgrade    upgradecommand.Runtime
	Registry   func() predicate.Registry
}

func (m Runtime) ValidateUpgrade(ctx context.Context) error {
	return m.Invocation.ValidateUpgrade(ctx)
}

func (m Runtime) Ensure(parent context.Context, request nativeupgrade.NativeMaintenanceRequest) (observed nativeupgrade.NativeTransition, resultErr error) {
	if err := m.ValidateUpgrade(parent); err != nil {
		return observed, err
	}
	ctx, cancel := supervisortime.ControlContextWithParent(parent, m.Upgrade.Options())
	defer cancel()
	if err := m.ValidateUpgrade(ctx); err != nil {
		return nativeupgrade.NativeTransition{}, err
	}
	control, refresh, err := controlFor(request)
	if err != nil {
		return observed, err
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, request.Root, m.Registry())
	if err != nil {
		return observed, err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return observed, err
	}
	if err = checkRoot(ctx, store, pin, request.ExpectedRoot); err != nil {
		return observed, err
	}
	if request.Intent == nativeupgrade.NativeMaintenanceInstallation && request.OperationID == "" {
		absent, absenceErr := pueue.PrivateSupervisorDirectoryAbsent(ctx, pin)
		if absenceErr != nil || absent {
			return observed, errors.Join(absenceErr, checkRoot(ctx, store, pin, request.ExpectedRoot))
		}
	}
	return project(m.Upgrade.Ensure(ctx, commandinput.Values{Root: request.Root}, store, control, refresh))
}

func controlFor(request nativeupgrade.NativeMaintenanceRequest) (infraupgrade.UpgradeRequest, bool, error) {
	if request.Root == "" || request.ExpectedRoot == "" {
		return infraupgrade.UpgradeRequest{}, false, taskfault.ErrIdentityMismatch
	}
	control := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure}
	refresh := request.OperationID == ""
	if request.OperationID != "" {
		if _, err := upgradestate.ParseUpgradeOperationID(request.OperationID); err != nil {
			return infraupgrade.UpgradeRequest{}, false, err
		}
		control.Action, control.OperationID = infraupgrade.UpgradeComplete, infraupgrade.UpgradeOperationID(request.OperationID)
	}
	switch request.Intent {
	case nativeupgrade.NativeMaintenanceInstallation:
	case nativeupgrade.NativeMaintenanceReadyCurrent:
		if request.OperationID == "" {
			return infraupgrade.UpgradeRequest{}, false, upgradestate.ErrPrivateUpgradeOperation
		}
		control.Action, refresh = infraupgrade.UpgradeReadyCurrent, false
	default:
		return infraupgrade.UpgradeRequest{}, false, task.ErrInvalidPermit
	}
	return control, refresh, nil
}

func checkRoot(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, expected string) error {
	current, err := store.PinRootContext(ctx)
	token, tokenErr := store.RootTokenContext(ctx)
	if err != nil || tokenErr != nil || !current.Equal(pin) || token != expected {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err, tokenErr)
	}
	return ctx.Err()
}

func project(response controlresponse.Envelope, code int, err error) (nativeupgrade.NativeTransition, error) {
	observed := observation(response)
	if err != nil {
		return observed, err
	}
	if code == 3 {
		if control := response.SupervisorControl; control != nil && control.NextAction == "stop_and_report" {
			return observed, nativeupgrade.ErrNativeUpgradeReviewRequired
		}
		return observed, nativeupgrade.ErrNativeUpgradePending
	}
	if code != 0 {
		return observed, prooferr.Classify(task.ErrEvidenceFault, errors.New("native maintenance returned an invalid control result"))
	}
	return observed, nil
}

func observation(response controlresponse.Envelope) nativeupgrade.NativeTransition {
	control := response.SupervisorControl
	if control == nil || control.Upgrade == nil || control.Upgrade.OperationID == "" {
		return nativeupgrade.NativeTransition{}
	}
	observed := control.Upgrade
	return nativeupgrade.NativeTransition{OperationID: observed.OperationID, Phase: observed.Phase, Pending: !observed.Completed}
}
