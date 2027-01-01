package schedulelookup

import (
	"fmt"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(a commandinput.Values) error {
	if a.ScheduleAction == "list" {
		return contract.ValidateSchedulePage(contract.SchedulePage{AfterScheduleID: a.ScheduleAfter, Limit: a.ScheduleLimit})
	}
	if a.ScheduleAction == "history" {
		_, err := HistoryPage(a)
		return err
	}
	if a.ScheduleAction == "execution" {
		return recordid.ValidateTaskID(a.TaskID)
	}
	return recordid.ValidateTaskID(a.ScheduleID)
}

func HistoryPage(a commandinput.Values) (contract.HistoryPage, error) {
	page := contract.HistoryPage{ScheduleID: a.ScheduleID, Limit: a.ScheduleLimit}
	if a.ScheduleBefore != "" {
		before, err := time.Parse(time.RFC3339Nano, a.ScheduleBefore)
		if err != nil {
			return page, fmt.Errorf("history --before must be RFC3339Nano: %w", err)
		}
		before = before.UTC()
		page.Before = &before
	}
	return page, contract.ValidateHistoryPage(page)
}

func MissingRoot(root string, err error) bool {
	if !pathstate.OnlyMissing(err) {
		return false
	}
	_, statErr := os.Lstat(root)
	return pathstate.OnlyMissing(statErr)
}

func MissingResult(a commandinput.Values, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	if a.ScheduleAction == "list" {
		rows := []scheduleview.ListRow{}
		response.Schedules = &rows
		return response, 0, nil
	}
	response.Schedule = &scheduleview.Response{ID: a.ScheduleID}
	return commandfailure.Result(response, &contract.NotFoundError{Kind: contract.ScheduleRecord, ID: a.ScheduleID}, 1)
}

func IsQuery(a commandinput.Values) bool {
	return a.ScheduleAction == "list" || a.ScheduleAction == "show" || a.ScheduleAction == "history" || a.ScheduleAction == "execution" || a.ScheduleAction == "health" || (a.ScheduleAction == "policy" && a.SchedulePolicyOperation == "get")
}
