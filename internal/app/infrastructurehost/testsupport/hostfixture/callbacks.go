package hostfixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Callbacks() hostoptions.Callbacks {
	return hostoptions.Callbacks{
		MaintenanceLaunch: func(context.Context, string, string, []string) error { return nil },
		SuccessfulCleanup: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (pueue.PrivateQueueCleanupPlan, error) {
			return pueue.PrivateQueueCleanupPlan{}, nil
		},
		TerminalEvidence: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error { return nil },
		TerminalCustody: func(context.Context, string, supervisorref.SupervisorRef, pueue.PrivateTerminalCustodyScope) error {
			return nil
		},
		MigrationAuthorization: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error { return nil },
	}
}
