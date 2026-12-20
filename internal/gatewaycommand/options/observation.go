package options

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"
	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"
)

// GUIUpgradeResumeCurrentControl accepts no caller-selected target or operation.
type GUIUpgradeResumeCurrentControl interface {
	ResumeRetainedGUIUpgradeCurrent(context.Context, guiresume.GUIUpgradeResumeCurrentRequest) (guiupgrade.Result, error)
}

// GUIUpgradeInvocationObserver exposes passive owner facts without effecting controls.
type GUIUpgradeInvocationObserver interface {
	ObserveGUIUpgradeInvocation(context.Context, guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error)
}

// GUIUpgradeProgressObserver reads journal progress without effecting controls.
type GUIUpgradeProgressObserver interface {
	ObserveGUIUpgradeProgress(context.Context, guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error)
}
