package runnerdeadline

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func SupervisorContextForRunner(req *taskspec.TaskRecord, options pueue.Options) (context.Context, context.CancelFunc) {
	controlTimeout := pueue.PrivateControlTimeout(options)
	if budget := time.Duration(req.BudgetNanos); budget > controlTimeout {
		controlTimeout = budget
	}
	return context.WithTimeout(context.Background(), controlTimeout)
}
