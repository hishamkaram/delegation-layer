package ownerframe

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func PreparationAction(operation infrastartup.InitialOperation) OwnerAction {
	switch operation.Kind {
	case "", infrastartup.InitialEnsureOwn:
		return OwnerEnsureOwn
	case infrastartup.InitialPrepareContinuation:
		return OwnerPrepareContinuation
	case infrastartup.InitialRecoverSaved:
		return OwnerRecoverSaved
	case infrastartup.InitialMigrateOwn:
		return OwnerMigrateOwn
	case infrastartup.InitialRuntimeRestart:
		return OwnerRuntimeRestart
	case infrastartup.InitialUpgradePreflight:
		return ""
	default:
		return ""
	}
}

func (r OwnerRequest) PreparationOperation() infrastartup.InitialOperation {
	switch r.Action {
	case OwnerEnsureOwn:
		return infrastartup.InitialOperation{}
	case OwnerPrepareContinuation:
		return infrastartup.InitialOperation{Kind: infrastartup.InitialPrepareContinuation, Source: r.Source}
	case OwnerRecoverSaved:
		return infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: r.Source}
	case OwnerMigrateOwn:
		return infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
	case OwnerRuntimeRestart:
		return infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: r.RestartFrom}
	case OwnerEnsureOther:
		return r.Initial
	case OwnerStatus, OwnerRuntimeRestartPreflight:
		return infrastartup.InitialOperation{}
	default:
		return infrastartup.InitialOperation{Kind: infrastartup.InitialOperationKind(r.Action)}
	}
}

func (r OwnerReply) PreparationOutcome() infrapreparation.PreparationOutcome {
	return infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationCondition(r.Code), Startup: r.Startup, Disposition: r.Disposition, Report: r.Report, RuntimeRestart: r.RuntimeRestart, Failure: r.Failure}
}
