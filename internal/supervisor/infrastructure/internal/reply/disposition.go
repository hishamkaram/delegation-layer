package reply

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func validateOwnerServerDisposition(disposition infradisposition.Disposition, selected infralaunch.LaunchContextReference) error {
	if err := disposition.Validate(); err != nil {
		return err
	}
	if disposition.Kind == infradisposition.DispositionStarted && disposition.Context != selected {
		return infraorigin.ErrIdentity
	}
	return nil
}
