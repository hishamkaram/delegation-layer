package authority

import (
	"context"

	"example.test/fixture/internal/taskdir"
	"example.test/fixture/internal/workspaces/description"
)

// proving reads with proof and only compares the passive mode.
func proving(ctx context.Context, dir *taskdir.ControlDir, reading taskdir.ControlReading) error {
	if reading == taskdir.ObserveControlReads {
		return nil
	}
	return dir.ReadWithLock(ctx, taskdir.ProveControlReads, func(*taskdir.ControlTransaction) error { return nil })
}

// reportOnly delegates to a report-only reader; comparing the proving mode
// selects nothing here, so it acts on nothing.
func reportOnly(ctx context.Context, dir *taskdir.ControlDir, reading taskdir.ControlReading) (bool, error) {
	if reading == taskdir.ProveControlReads {
		return false, nil
	}
	return description.DescribeTask(ctx, dir)
}
