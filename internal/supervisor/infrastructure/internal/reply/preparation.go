package reply

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func ValidatePreparation(outcome infrapreparation.PreparationOutcome, action ownerframe.OwnerAction, restartFrom infrastartup.StartupReference, selected infralaunch.LaunchContextReference) error {
	if action == ownerframe.OwnerRuntimeRestart || outcome.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) {
		if err := outcome.RuntimeRestart.ValidateDisposition(outcome.Disposition); err != nil {
			return err
		}
	}
	if outcome.Disposition != (infradisposition.Disposition{}) {
		if err := validateOwnerServerDisposition(outcome.Disposition, selected); err != nil {
			return err
		}
	}
	if outcome.Report != (infrapreparation.ManualMigrationReport{}) {
		if action != ownerframe.OwnerMigrateOwn || outcome.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) {
			return infraorigin.ErrIdentity
		}
		return outcome.Report.Validate()
	}
	if outcome.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) {
		if action != ownerframe.OwnerRuntimeRestart || outcome.RuntimeRestart.From != restartFrom {
			return infraorigin.ErrIdentity
		}
		return outcome.RuntimeRestart.Validate()
	}
	return nil
}
