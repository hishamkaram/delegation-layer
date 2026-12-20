package operation

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// LoadOperationReport is LoadOperation for a description of the operation.
// Its lifetime reads observe too, so a closure read through it is a report.
func LoadOperationReport(ctx context.Context, store *taskdir.Store, id string) (*Operation, error) {
	operation, err := loadOperation(ctx, store, id, taskdir.ObserveControlReads)
	if err != nil {
		return nil, err
	}
	operation.ControlLifetime = operation.ControlLifetime.Reporting()
	return operation, nil
}

// Reporting returns a report handle over o's journal. It borrows o: only o is
// closed, and the view is not used after that.
func (o *Operation) Reporting() *Operation {
	view := *o
	view.reading, view.borrowed = taskdir.ObserveControlReads, true
	view.ControlLifetime = o.ControlLifetime.Reporting()
	return &view
}
