package migrationphase

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ResolutionFailure(ctx context.Context, root string, response controlresponse.Envelope, identity execidentity.ExecutableIdentity, err error) (controlresponse.Envelope, int, error) {
	if identity != execidentity.ExecutableIdentityInstalledPathV1 {
		response.SupervisorControl.NextAction = "stop_and_report"
	}
	if identity != execidentity.ExecutableIdentityInstalledPathV1 && prooferr.DecisionIs(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		resumePending, phaseErr := Pending(ctx, root)
		if phaseErr != nil {
			return supervisorview.Cause(response, "supervisor migration journal could not be resolved", errors.Join(err, phaseErr), 1)
		}
		if resumePending {
			response.SupervisorControl.NextAction = "run_supervisor_migrate"
		}
	}
	return supervisorview.Cause(response, "supervisor migration journal could not be resolved", err, 1)
}
