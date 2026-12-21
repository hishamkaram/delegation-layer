package schedulequery

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

func List(ctx context.Context, store contract.Store, a commandinput.Values, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	page, err := store.ListSchedules(ctx, contract.SchedulePage{AfterScheduleID: a.ScheduleAfter, Limit: a.ScheduleLimit})
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	rows := make([]scheduleview.ListRow, 0, len(page.Schedules))
	for _, item := range page.Schedules {
		rows = append(rows, scheduleview.FromSummary(item))
	}
	response.Schedules = &rows
	if page.More && len(rows) > 0 {
		response.ScheduleCursor = rows[len(rows)-1].ID
	}
	if err := responsejson.Write(io.Discard, response); err != nil {
		return commandfailure.Result(controlresponse.New("schedule"), err, 1)
	}
	return response, 0, nil
}

func Show(ctx context.Context, store contract.Store, id string, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	response.Schedule = &scheduleview.Response{ID: id}
	item, err := store.GetSchedule(ctx, id)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	projection, err := scheduleview.Show(item)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	response.Schedule = &projection
	if err = responsejson.Write(io.Discard, response); err != nil {
		response.Schedule = &scheduleview.Response{ID: id}
		return commandfailure.Result(response, err, 1)
	}
	if err = responsehuman.Write(io.Discard, response); err != nil {
		response.Schedule = &scheduleview.Response{ID: id}
		return commandfailure.Result(response, err, 1)
	}
	return response, 0, nil
}
