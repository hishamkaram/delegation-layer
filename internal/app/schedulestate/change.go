package schedulestate

import (
	"context"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	schedulestate "github.com/hishamkaram/delegation-layer/internal/scheduler/command/state"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

func Change(ctx context.Context, store contract.Store, a commandinput.Values, response controlresponse.Envelope, now time.Time) (controlresponse.Envelope, int, error) {
	response.Schedule = &scheduleview.Response{ID: a.ScheduleID}
	current, err := store.GetSchedule(ctx, a.ScheduleID)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if resumed, code, resultErr, ok := resumeHeld(ctx, store, a, current, response, now); ok {
		return resumed, code, resultErr
	}

	change, warning, err := schedulestate.PlanStateChange(current, a.ScheduleAction, now)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	response.Schedule.State = change.To
	if warning != nil {
		response.ScheduleWarnings = []scheduleview.Warning{{Code: warning.Code, Message: warning.Message}}
	}
	if err = responsejson.Write(io.Discard, response); err != nil {
		return commandfailure.Result(response, err, 1)
	}
	observed, err := schedulestate.ApplyStateChange(ctx, store, change)
	if err != nil {
		response.Schedule.NextAction = "inspect_schedule"
		response.Schedule.State = observed
		return commandfailure.Result(response, err, 1)
	}

	return response, 0, nil
}

func resumeHeld(ctx context.Context, store contract.Store, a commandinput.Values, current contract.Schedule, response controlresponse.Envelope, now time.Time) (controlresponse.Envelope, int, error, bool) {
	if a.ScheduleAction != "resume" {
		return controlresponse.Envelope{}, 0, nil, false
	}
	reliability, ok := store.(contract.ReliabilityStore)
	if !ok {
		return controlresponse.Envelope{}, 0, nil, false
	}
	hold, err := reliability.QuotaHold(ctx, a.ScheduleID)
	if err != nil {
		envelope, code, cause := commandfailure.Result(response, err, 1)
		return envelope, code, cause, true
	}
	if current.State != contract.StatePaused && hold == nil {
		return controlresponse.Envelope{}, 0, nil, false
	}
	if err = reliability.ResumeWithHold(ctx, a.ScheduleID, now); err != nil {
		envelope, code, cause := commandfailure.Result(response, err, 1)
		return envelope, code, cause, true
	}
	response.Schedule.State = contract.StateEnabled
	if now.Before(current.Cursor) {
		response.ScheduleWarnings = []scheduleview.Warning{{Code: "clock_behind_cursor", Message: "Clock is behind the schedule cursor; the cursor was preserved."}}
	}
	return response, 0, nil, true
}
