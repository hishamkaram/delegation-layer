package schedulequery

import (
	"context"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulelookup"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

func scheduleHistory(ctx context.Context, store contract.Store, a commandinput.Values, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	query, err := schedulelookup.HistoryPage(a)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	response.ScheduleHistory = &scheduleview.HistoryResponse{ScheduleID: a.ScheduleID}
	page, err := store.History(ctx, query)
	if err != nil {
		return Failure(response, err)
	}
	response.ScheduleHistory.Entries = make([]scheduleview.HistoryEntry, 0, len(page.Entries))
	for _, entry := range page.Entries {
		row, err := scheduleview.ProjectHistoryEntry(a.ScheduleID, entry)
		if err != nil {
			return Failure(response, err)
		}
		response.ScheduleHistory.Entries = append(response.ScheduleHistory.Entries, row)
	}
	if next, more, err := page.Next(query); err != nil {
		return Failure(response, err)
	} else if more {
		response.ScheduleHistory.NextBefore = next.Before.Format(time.RFC3339Nano)
	}
	if err := responsejson.Write(io.Discard, response); err != nil {
		response.ScheduleHistory.Entries = nil
		response.ScheduleHistory.NextBefore = ""
		return Failure(response, err)
	}
	return response, 0, nil
}
