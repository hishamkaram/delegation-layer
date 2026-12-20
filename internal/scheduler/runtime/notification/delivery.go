package notification

import (
	"context"
	"time"

	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

type HookRunner interface {
	RunHook(context.Context, schedulehookcontract.FailureHook, schedulehookcontract.Notification) (string, error)
}

type Delivery struct {
	Store interface {
		GetSchedule(context.Context, string) (contract.Schedule, error)
	}
	Clock             interface{ Now() time.Time }
	NewNotificationID func() (string, error)
	Hooks             HookRunner
	Report            func(scheduleoccurrence.Occurrence, string, string)
}

func (d Delivery) Send(ctx context.Context, store contract.ReliabilityStore, id string) error {
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	schedule, err := d.Store.GetSchedule(readCtx, id)
	if err != nil {
		return err
	}
	if schedule.Definition.Hook == nil {
		return nil
	}
	eventID, err := d.NewNotificationID()
	if err != nil {
		return err
	}
	notice, err := store.ClaimNotification(readCtx, id, eventID, d.Clock.Now().UTC())
	if err != nil || notice == nil {
		return err
	}
	result := "unavailable"
	if d.Hooks != nil {
		hookCtx, stop := context.WithTimeout(ctx, schedule.Definition.Hook.Timeout)
		result, err = d.Hooks.RunHook(hookCtx, *schedule.Definition.Hook, *notice)
		stop()
		if err != nil {
			d.Report(scheduleoccurrence.Occurrence{ScheduleID: id, TaskID: notice.LastTaskID}, "hook", "hook_failed")
		}
	}
	if validationErr := schedulehookcontract.ValidateNotificationResult(result); validationErr != nil {
		result = "uncertain"
	}
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	return store.FinishNotification(saveCtx, eventID, result)
}
