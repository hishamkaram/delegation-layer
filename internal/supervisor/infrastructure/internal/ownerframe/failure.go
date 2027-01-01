package ownerframe

import (
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func (r OwnerReply) InitialFailureFor(request OwnerRequest, intent infrastartup.StartupIntent) bool {
	if request.InitialResultFor == (infrastartup.StartupReference{}) || request.InitialResultFor != request.Owner || intent.Inputs.Kind != infrastartup.StartupRootOwner || request.PreparationOperation().Normalized() != intent.Inputs.Initial.Normalized() {
		return false
	}
	if request.Context != (infralaunch.LaunchContextReference{}) && request.Context != intent.Inputs.Context {
		return false
	}
	switch r.Code {
	case OwnerFault, OwnerBusy, OwnerIncompatible, OwnerTimeout:
		return r.Failure != (infrapreparation.PreparationFailure{})
	case OwnerOK, OwnerPending, OwnerRefused, OwnerStarting:
		return false
	}
	return false
}
