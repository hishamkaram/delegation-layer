package historicalpair

import (
	"context"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/controlenv"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Options() pueue.Options {
	return pueue.Options{
		ObservationTimeout: pueue.DefaultObservationTimeout,
		Environment:        controlenv.Snapshot(os.Environ()),
		SuccessfulCleanupAuthorizer: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (pueue.PrivateQueueCleanupPlan, error) {
			return pueue.PrivateQueueCleanupPlan{}, nil
		},
		PrivateMigrationAuthorizer: func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
			if len(jobs) != 0 {
				return fmt.Errorf("historical migration fixture observed %d queue jobs", len(jobs))
			}
			return nil
		},
	}
}
