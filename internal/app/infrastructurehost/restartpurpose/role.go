package restartpurpose

import (
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Role(operation infrastructure.Operation, from infrarestart.RuntimeRestartReference) (infrarestart.RuntimeRestartReference, bool, error) {
	if err := operation.Validate(); err != nil {
		return infrarestart.RuntimeRestartReference{}, false, err
	}
	if err := from.Validate(); err != nil {
		return infrarestart.RuntimeRestartReference{}, false, err
	}
	intent := operation.Intent()
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil || from.RootID != intent.Inputs.RootID {
		return infrarestart.RuntimeRestartReference{}, false, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	reference := infrarestart.RuntimeRestartReference{RootID: from.RootID, Startup: current}
	if current == from.Startup {
		return reference, true, nil
	}
	initial := intent.Inputs.Initial
	if initial.Kind != infrastartup.InitialRuntimeRestart || initial.RestartFrom != from.Startup {
		return infrarestart.RuntimeRestartReference{}, false, infraprotocol.ErrOwnerRequest
	}
	// Validated runtime-purpose input requires accepted outside provenance; the
	// fixed child independently checked its actual birth environment.
	return reference, false, nil
}
