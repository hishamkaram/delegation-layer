// Package scanread models the supervisor's mode-dependent evidence reads.
package scanread

import (
	"context"
	"os"

	"example.test/fixture/internal/taskdir/taskfacts"

	"example.test/fixture/internal/taskdir"
)

type Mode int

// Registration of the two proving modes permits no other action.
func (mode Mode) TaskClosure(ctx context.Context, store *taskdir.Store, id string) error {
	switch mode {
	case 0:
		return store.ReadTaskExecutionClosureContext(ctx, id) // want "authority/acting-reader acting function uses report-only taskdir.Store).ReadTaskExecutionClosureContext; it mutates through os.Remove"
	case 1:
		return store.ProveTaskExecutionClosureContext(ctx, id)
	case 2:
		return store.ProveTaskExecutionClosureWithoutMemoContext(ctx, id)
	default:
		return os.Remove("out")
	}
}

// An ended-row assessment can choose a report or a fully proven inspection.
// A publication-only proof does not cover a decision to migrate the row.
func (Mode) InspectEndedTask(ctx context.Context, td *taskdir.TaskDir, prove, publicationOnly bool) (*taskfacts.TaskInspection, error) {
	if prove {
		return td.InspectDurableContext(ctx)
	}
	if publicationOnly {
		return td.InspectPublicationContext(ctx)
	}
	return td.InspectContext(ctx) // want "authority/acting-reader acting function uses report-only taskdir.TaskDir).InspectContext; it uses writer taskdir.TaskDir).InspectPublicationContext"
}
