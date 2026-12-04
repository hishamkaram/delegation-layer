package workspaces

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// DescribeCheckpoint reads only committed creation/removal metadata. Unlike
// ObserveCheckpoint it never qualifies, redrives, schedules or recovers a helper.
func DescribeCheckpoint(ctx context.Context, store *taskdir.Store, id string) (description CheckpointDescription, resultErr error) {
	operation, err := loadCheckpointCreation(ctx, store, id)
	if err != nil {
		return description, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	return describeCheckpoint(ctx, operation)
}
