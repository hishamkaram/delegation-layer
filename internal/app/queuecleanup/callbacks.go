package queuecleanup

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func AuthorizeSuccessful(ctx context.Context, stateRoot string, supervisor supervisorref.SupervisorRef, jobs []queuestatus.Job) (plan pueue.PrivateQueueCleanupPlan, resultErr error) {
	return New().AuthorizeSuccessfulCleanup(ctx, stateRoot, supervisor, jobs)
}

func PrepareTerminal(ctx context.Context, root string, supervisor supervisorref.SupervisorRef, jobs []queuestatus.Job) (resultErr error) {
	return New().PrepareTerminalEvidence(ctx, root, supervisor, jobs)
}
