package restartrequest

import (
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func Validate(intent infrastartup.StartupIntent, request ownerframe.OwnerRequest) error {
	if request.Action != ownerframe.OwnerRuntimeRestart {
		return nil
	}
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return err
	}
	if request.RestartFrom == current {
		return nil
	}
	inputs := intent.Inputs
	if inputs.Initial.Kind != infrastartup.InitialRuntimeRestart || inputs.Initial.RestartFrom != request.RestartFrom || inputs.RuntimeProducer != infrastartup.ProducerOutside {
		return infraprotocol.ErrOwnerRequest
	}
	return nil
}
