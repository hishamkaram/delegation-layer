// Package checkpoint holds registered observers.
package checkpoint

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

// DescribeLoadedCheckpoint is a registered observer that reads in proving mode.
func DescribeLoadedCheckpoint(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.ReadWithLock(ctx, taskdir.ProveControlReads, func(*taskdir.ControlTransaction) error { return nil }) // want "authority/report-only report-only function reads in proving mode taskdir.ProveControlReads"
}

// Checkpoint keeps DescribeLoadedCheckpoint referenced.
func Checkpoint(ctx context.Context, dir *taskdir.ControlDir) error {
	return DescribeLoadedCheckpoint(ctx, dir)
}
