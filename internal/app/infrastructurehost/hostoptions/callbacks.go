package hostoptions

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Callbacks is immutable native application composition. It carries no launch
// inputs; accepted context owns executable, environment and resident guards.
type Callbacks struct {
	MaintenanceLaunch           func(context.Context, string, string, []string) error
	SuccessfulCleanup           func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (pueue.PrivateQueueCleanupPlan, error)
	TerminalEvidence            func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error
	TerminalCustody             func(context.Context, string, supervisorref.SupervisorRef, pueue.PrivateTerminalCustodyScope) error
	MigrationAuthorization      func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error
	RuntimeRestartAuthorization func(context.Context, *taskdir.Store, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef, []queuestatus.Job) error
}

func (c Callbacks) ApplyTo(options pueue.Options) pueue.Options {
	if options.PrivateMaintenanceLauncher == nil && options.ControlOwnerExecutable != "" {
		options.PrivateMaintenanceLauncher = c.MaintenanceLaunch
	}
	if options.SuccessfulCleanupAuthorizer == nil {
		options.SuccessfulCleanupAuthorizer = c.SuccessfulCleanup
	}
	if options.PrivateTerminalEvidencePreparer == nil {
		options.PrivateTerminalEvidencePreparer = c.TerminalEvidence
	}
	if options.PrivateTerminalCustodyReleaser == nil {
		options.PrivateTerminalCustodyReleaser = c.TerminalCustody
	}
	if options.PrivateMigrationAuthorizer == nil {
		options.PrivateMigrationAuthorizer = c.MigrationAuthorization
	}
	return options
}
