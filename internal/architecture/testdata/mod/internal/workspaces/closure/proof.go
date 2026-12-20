package closure

import (
	"context"
	"os"

	"example.test/fixture/internal/taskdir"
)

// ReportOperationProof is a registered observer that mutates outside the
// journal and deletes a cache record.
func ReportOperationProof(ctx context.Context, dir *taskdir.ControlDir, path string) error {
	td := &taskdir.TaskDir{ID: path}
	if _, _, err := td.ProvePreparedRecords(); err != nil { // want "authority/report-only report-only function uses writer taskdir.TaskDir).ProvePreparedRecords"
		return err
	}
	if err := os.Remove(path); err != nil { // want "authority/report-only report-only function mutates through os.Remove"
		return err
	}
	return dir.TryObserve(ctx, func(tx *taskdir.ControlTransaction) error {
		return tx.RemoveCacheRecord("observation", 1, path) // want "authority/report-only report-only function uses writer taskdir.ControlTransaction).RemoveCacheRecord" "ownership/journal taskdir.ControlTransaction).RemoveCacheRecord referenced outside its owners: control writes belong to the journal owner"
	})
}

// ReportOperation keeps ReportOperationProof referenced.
func ReportOperation(ctx context.Context, dir *taskdir.ControlDir, path string) error {
	return ReportOperationProof(ctx, dir, path)
}
