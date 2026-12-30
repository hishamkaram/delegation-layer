package skipping

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
)

type Store interface {
	RecordSkip(context.Context, contract.Skip) error
	GetSchedule(context.Context, string) (contract.Schedule, error)
}

func Record(ctx context.Context, store Store, summary contract.ScheduleSummary, span contract.SkipSpan) error {
	id := summary.Header.ScheduleID
	err := store.RecordSkip(ctx, contract.Skip{ScheduleID: id, ExpectedCursor: summary.Cursor, Span: span})
	if err == nil {
		return nil
	}
	// Pause/delete and cursor races are normal. Read the committed state before
	// returning to metadata discovery; never overwrite its cursor or paused span.
	if _, readErr := store.GetSchedule(ctx, id); readErr != nil {
		return fmt.Errorf("scheduler skip readback %s: %w", id, runfailure.Unresolved(err, readErr))
	}
	if runfailure.OnlyCauses(err, contract.ErrConflict) {
		return ErrConflict
	}
	return fmt.Errorf("scheduler skip %s: %w", id, err)
}

// ErrConflict is consumed by the scan, so a lost skip CAS does not use its
// uncommitted cursor to make another decision in the same pass.
var ErrConflict = errors.New("scheduler skip state changed")
