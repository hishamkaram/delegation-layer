package managedproof

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// StartedForTest resumes the actual worker reread after a qualified Wait.
// Production callers must pass through Read and its receipt and closure checks.
func StartedForTest(ctx context.Context, o Reader, wait *lifetimerecord.LifetimeWorkerWaitRecord, cause string) (*contract.ResultRecord, bool, error) {
	return started(ctx, o, wait, cause)
}
