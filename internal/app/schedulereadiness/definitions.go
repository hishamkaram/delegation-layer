package schedulereadiness

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	hostprotocol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// CheckDefinitions runs before resident readiness. A stored definition
// this build cannot read is an explicit incompatibility, never a crash loop.
func CheckDefinitions(ctx context.Context, schedules contract.Store) error {
	page := contract.SchedulePage{Limit: contract.MaxPageLimit}
	for ctx.Err() == nil {
		result, err := schedules.ListSchedules(ctx, page)
		if err != nil {
			return definitionReadError("reading saved scheduler definitions", err)
		}
		for _, summary := range result.Schedules {
			id := summary.Header.ScheduleID
			if id <= page.AfterScheduleID {
				return fmt.Errorf("%w: unordered definition page", hostprotocol.ErrIncompatible)
			}
			page.AfterScheduleID = id
			if _, err = schedules.GetSchedule(ctx, id); err != nil {
				return definitionReadError("reading saved schedule "+id, err)
			}
		}
		if !result.More {
			return nil
		}
		if len(result.Schedules) == 0 {
			return fmt.Errorf("%w: empty definition continuation page", hostprotocol.ErrIncompatible)
		}
	}
	return ctx.Err()
}

func definitionReadError(subject string, err error) error {
	if prooferr.DecisionIs(err, task.ErrInvariantFault) || prooferr.DecisionIs(err, taskfault.ErrUnsupportedSchema) || prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return fmt.Errorf("%w: %s: %w", hostprotocol.ErrIncompatible, subject, err)
	}
	return fmt.Errorf("%s: %w", subject, err)
}
