package control

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/control/internal/launchcontext"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	installclient "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/client"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// MigrateOwn routes the explicit manual operation after the command's passive
// not-initialized check. It never stages content or acquires transition locks.
func (r ControlRuntime) MigrateOwn(ctx context.Context, store *taskdir.Store) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	if ctx == nil || store == nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, os.ErrInvalid
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	pin, err := store.PinRootContext(operation)
	if err != nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, err
	}
	if r.Routing == nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, ErrInfrastructureAuthorityUnavailable
	}
	client, err := installclient.ResolveInstalledSupervisorClient(r.Lookup)
	if err != nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, err
	}
	selected, err := launchcontext.Capture(pin, r.Options, client)
	if err != nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, err
	}
	disposition, report, err := r.Routing.MigrateOwn(operation, store, selected)
	err = errors.Join(err, CheckInfrastructureTarget(operation, store, pin))
	if err != nil {
		return disposition, report, err
	}
	if err = report.Validate(); err != nil {
		return disposition, report, err
	}
	if err = report.ValidateCondition(infradisposition.PreparationOK); err != nil {
		return disposition, report, err
	}
	if report.State != infrapreparation.ManualMigrationNotInitialized || disposition != (infradisposition.Disposition{}) {
		err = disposition.Validate()
	}
	return disposition, report, err
}
