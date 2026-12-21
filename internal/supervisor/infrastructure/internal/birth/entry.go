package birth

import (
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func ValidateEntry(intent infrastartup.StartupIntent, environment []string) error {
	if !intent.Inputs.Initial.RequiresOutsideProducer() {
		return nil
	}
	if err := ValidateProducer(intent.Inputs.Initial, intent.Inputs.RuntimeProducer); err != nil {
		return err
	}
	_, found, err := infraorigin.ReadOrigin(environment)
	if err != nil || found {
		return infraprotocol.ErrOwnerRequest
	}
	return nil
}
