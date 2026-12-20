package resource

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// LoadResourceReport is LoadResource for a description of the resource.
func LoadResourceReport(ctx context.Context, store *taskdir.Store, id string) (*Resource, error) {
	return loadResource(ctx, store, id, taskdir.ObserveControlReads)
}

// Reporting returns a report handle over r's journal. It borrows r: only r is
// closed, and the view is not used after that.
func (r *Resource) Reporting() *Resource {
	view := *r
	view.reading, view.borrowed = taskdir.ObserveControlReads, true
	return &view
}
