package reconciliation

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/notification"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/projection"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
)

type Result struct {
	After             string
	More              bool
	NotificationAfter string
	NotificationMore  bool
	Err               error
}

type Runner struct {
	Store             contract.Store
	Clock             interface{ Now() time.Time }
	Evidence          projection.Reader
	NewNotificationID func() (string, error)
	Hooks             notification.HookRunner
	Report            func(scheduleoccurrence.Occurrence, string, string)
}

func (r Runner) Page(ctx context.Context, store contract.ReliabilityStore, after, notificationAfter string) Result {
	pageCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	occurrences, more, err := store.ReconciliationPage(pageCtx, "", after, 16)
	if err != nil {
		return Result{Err: err}
	}
	projector := projection.Projector{Store: store, Clock: r.Clock, Evidence: r.Evidence}
	for _, o := range occurrences {
		after = o.TaskID
		stage, readErr := projector.Publish(pageCtx, o)
		if readErr != nil {
			if stage != projection.Read {
				return Result{Err: readErr}
			}
			r.Report(o, "health", "evidence_unavailable")
			if runfailure.FatalResultReadError(readErr) {
				return Result{Err: readErr}
			}
			if pageCtx.Err() != nil {
				return Result{After: after, More: more, Err: pageCtx.Err()}
			}
			continue
		}
	}
	// Notification claims are independently paged over persisted health, so a
	// crash after projection but before claiming cannot permanently lose an alert.
	schedules, err := r.Store.ListSchedules(pageCtx, contract.SchedulePage{AfterScheduleID: notificationAfter, Limit: 16})
	if err != nil {
		return Result{Err: err}
	}
	delivery := notification.Delivery{Store: r.Store, Clock: r.Clock, NewNotificationID: r.NewNotificationID, Hooks: r.Hooks, Report: r.Report}
	for _, summary := range schedules.Schedules {
		notificationAfter = summary.Header.ScheduleID
		if err := delivery.Send(ctx, store, summary.Header.ScheduleID); err != nil {
			return Result{Err: err}
		}
	}
	return Result{After: after, More: more, NotificationAfter: notificationAfter, NotificationMore: schedules.More}
}
