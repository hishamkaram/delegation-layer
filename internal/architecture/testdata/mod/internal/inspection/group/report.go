package group

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

// reportGroupRecords is a registered observer that runs its callback in an
// observing transaction.
func reportGroupRecords(ctx context.Context, dir *taskdir.ControlDir, fn func(*taskdir.ControlTransaction) error) error {
	return dir.TryObserve(ctx, fn)
}

// ReadGroupRequest reports a record through the observer; its callback may
// fill a caller-owned record.
func ReadGroupRequest(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	var record string
	err := reportGroupRecords(ctx, dir, func(tx *taskdir.ControlTransaction) error {
		return tx.Read("group.json", &record)
	})
	return record, err
}
