package teamreplay

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamintent"
)

func Recorded(store *taskdir.Store, id string, request dispatchrequest.DispatchRequest) (record *taskspec.TaskRecord, exists bool, resultErr error) {
	td, err := store.OpenTask(id)
	if task.RecordAbsent(err) {
		present, inspectErr := store.TaskEntryExists(id)
		if inspectErr != nil || present {
			return nil, present, prooferr.Classify(task.ErrEvidenceFault, err, inspectErr)
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	record, err = td.RecordedRequest()
	if err != nil {
		return nil, true, td.ProvePreparedRefusal(err)
	}
	// Only a conflict depends on the saved intent. Path resolution and
	// parsing the caller's budget may fail independently.
	if err = Validate(request, record); err != nil {
		return nil, true, Refusal(td, err)
	}
	return record, true, nil
}

func Refusal(td *taskdir.TaskDir, err error) error {
	if prooferr.DecisionIs(err, task.ErrRequestConflict) {
		return td.ProvePreparedConflict(err)
	}
	return err
}

func Validate(request dispatchrequest.DispatchRequest, old *taskspec.TaskRecord) error {
	if old == nil || old.Team == nil || request.TeamTarget == nil ||
		!teamintent.SameTarget(*request.TeamTarget, old.Team.Target) {
		return task.ErrRequestConflict
	}
	if request.ProjectRoot != "" {
		project := old.Team.Target.Team.Project
		root, err := config.CanonicalizePath(request.ProjectRoot)
		if err != nil {
			return err
		}
		if project == nil || project.Kind != "directory" || root != project.Path {
			return task.ErrRequestConflict
		}
	}
	intent := taskteam.TeamIntent{Provider: request.Provider, Auto: request.Auto, Config: request.Config}
	budget, err := old.ExecutionBudget()
	if err != nil {
		return err
	}
	return teamintent.Compare(intent, old.Team.Intent, old.Provider, budget)
}
