package operation

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A report handle describes current records. Its read methods check every
// record exactly as an acting handle does, canonical bytes included, but sync
// nothing: they issue no durability barrier and cannot fail on one. Nothing a
// report handle returns may authorize a durable change, so its record writers
// refuse with ErrReportHandle: they would act on a request the handle never
// proved.

// ErrReportHandle refuses a record write through a handle that only
// describes its journal.
var ErrReportHandle = fmt.Errorf("%w: an inspection report handle cannot change its journal", task.ErrInvalidPermit)

// LoadOperationReportContext is LoadOperationContext for a description of
// the operation. It waits for the journal's leases within ctx exactly as
// LoadOperationContext does, and so do the handle's read methods.
func LoadOperationReportContext(ctx context.Context, store *taskdir.Store, taskID string) (*Operation, error) {
	return loadOperation(ctx, store, taskID, taskdir.ObserveControlReads)
}

// reporting reports whether o only describes its journal.
func (o *Operation) reporting() bool {
	return o.reading == taskdir.ObserveControlReads
}

// requireActing refuses a write through a report handle.
func (o *Operation) requireActing() error {
	if o.reporting() {
		return ErrReportHandle
	}
	return nil
}
