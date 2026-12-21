package birth

import (
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func ValidateProducer(initial infrastartup.InitialOperation, kind infrastartup.ProducerKind) error {
	if initial.RequiresOutsideProducer() && kind != infrastartup.ProducerOutside {
		return infraprotocol.ErrOwnerRequest
	}
	return nil
}
