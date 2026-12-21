package nativecallbacks

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"
	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/restartauthority"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	maintenanceprocess "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/process"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Default() hostoptions.Callbacks {
	return hostoptions.Callbacks{
		MaintenanceLaunch:           maintenanceprocess.LaunchQueueMaintenanceOwnerWithEnvironment,
		SuccessfulCleanup:           queuecleanup.AuthorizeSuccessful,
		TerminalEvidence:            queuecleanup.PrepareTerminal,
		TerminalCustody:             queuecleanup.ReleaseCustody,
		MigrationAuthorization:      migrationqueue.Authorize,
		RuntimeRestartAuthorization: restartauthority.Authorize,
	}
}

func WithReporter(report func(error)) hostoptions.Callbacks {
	callbacks := Default()
	if report != nil {
		cleanup := queuecleanup.WithReporter(report)
		callbacks.SuccessfulCleanup = cleanup.AuthorizeSuccessfulCleanup
		callbacks.TerminalEvidence = cleanup.PrepareTerminalEvidence
		callbacks.TerminalCustody = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, scope pueue.PrivateTerminalCustodyScope) error {
			return queuecleanup.ReleaseCustodyWithReporter(ctx, root, binding, scope, report)
		}
		callbacks.MaintenanceLaunch = func(ctx context.Context, executable, root string, environment []string) error {
			_, err := maintenanceprocess.StartQueueMaintenanceOwnerWithReporter(ctx, executable, root, environment, report)
			return err
		}
	}
	return callbacks
}
