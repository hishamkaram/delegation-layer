package schedulequery

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulelookup"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulepolicy"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Run(parent context.Context, a commandinput.Values, registry func() predicate.Registry) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("schedule")
	switch a.ScheduleAction {
	case "execution":
		response.TaskID = a.TaskID
	case "history":
		response.ScheduleHistory = &scheduleview.HistoryResponse{ScheduleID: a.ScheduleID}
	}
	if err := schedulelookup.Validate(a); err != nil {
		return commandfailure.Result(response, err, 2)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return Failure(response, err)
	}
	ctx, cancel := context.WithTimeout(parent, schedulecommand.OperationTimeout)
	defer cancel()
	evidence, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		if (a.ScheduleAction == "list" || a.ScheduleAction == "show") && schedulelookup.MissingRoot(root, err) {
			return schedulelookup.MissingResult(a, response)
		}
		return Failure(response, err)
	}
	defer func() { result, exitCode, resultErr = AfterClose(result, exitCode, resultErr, evidence.Close()) }()
	response.RootID = evidence.RootID()
	store, err := schedulestorage.OpenReadOnly(ctx, evidence)
	if err != nil {
		if (a.ScheduleAction == "list" || a.ScheduleAction == "show") && pathstate.OnlyMissing(err) {
			return schedulelookup.MissingResult(a, response)
		}
		return Failure(response, err)
	}
	defer func() { result, exitCode, resultErr = AfterClose(result, exitCode, resultErr, store.Close()) }()
	return Execute(ctx, store, evidence, a, response)
}

func Execute(ctx context.Context, store contract.Store, evidence *taskdir.ReadOnlyStore, a commandinput.Values, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	if a.ScheduleAction == "list" {
		return List(ctx, store, a, response)
	}
	if a.ScheduleAction == "show" {
		return Show(ctx, store, a.ScheduleID, response)
	}
	if a.ScheduleAction == "health" {
		return scheduleHealth(ctx, store, a.ScheduleID, response)
	}
	if a.ScheduleAction == "policy" {
		return schedulepolicy.Execute(ctx, store, a, response)
	}
	if a.ScheduleAction == "history" {
		return scheduleHistory(ctx, store, a, response)
	}
	return scheduleExecution(ctx, store, evidence, a.TaskID, response)
}

func scheduleExecution(ctx context.Context, schedules contract.Store, evidence *taskdir.ReadOnlyStore, id string, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	occurrence, err := schedules.GetOccurrence(ctx, id)
	if err != nil {
		return Failure(response, err)
	}
	if err = scheduleoccurrence.ValidateOccurrence(occurrence); err != nil {
		return Failure(response, err)
	}
	if occurrence.TaskID != id {
		return Failure(response, taskfault.ErrIdentityMismatch)
	}
	item := &scheduleview.ExecutionResponse{Occurrence: scheduleview.ProjectOccurrence(occurrence), NextAction: "inspect_task"}
	response.ScheduleExecution = item
	schedule, err := schedules.GetSchedule(ctx, occurrence.ScheduleID)
	if err != nil {
		return Failure(response, err)
	}
	if schedule.Definition.ScheduleID != occurrence.ScheduleID {
		return Failure(response, taskfault.ErrIdentityMismatch)
	}
	projection, err := scheduleTaskEvidence(ctx, evidence, id)
	if err != nil {
		return Failure(response, err)
	}
	item.LocalEvidence, item.Complete = &projection, true
	// The generic task axes derive from local evidence, never the cached row.
	response.Admission, response.Liveness, response.Publication = projection.Admission, projection.Liveness, projection.Publication
	item.NextAction = scheduleExecutionNextAction(projection)
	if projection.TaskPresence == "absent" {
		item.NextAction = "inspect_schedule"
		if occurrence.Attempt != nil {
			item.NextAction = occurrence.Attempt.NextAction
		}
	}
	if err = responsejson.Write(io.Discard, response); err != nil {
		item.LocalEvidence, item.Complete = nil, false
		return Failure(response, err)
	}
	if err = responsehuman.Write(io.Discard, response); err != nil {
		item.LocalEvidence, item.Complete = nil, false
		return Failure(response, err)
	}
	return response, 0, nil
}
