package teamreplay

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamintent"
)

// Recorded returns the saved request a Team dispatch repeats. exists is false
// while creation can still save one; the caller then selects the Member again.
func Recorded(store *taskdir.Store, id string, request dispatchrequest.DispatchRequest) (record *taskspec.TaskRecord, exists bool, resultErr error) {
	record, exists, err := store.SavedRequest(id)
	if err != nil || !exists {
		return nil, exists, err
	}
	// The read above proved the saved intent this comparison refuses on.
	if err = Validate(request, record); err != nil {
		return nil, true, err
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
	return teamintent.Compare(intent, request.InteractionOmitted, old)
}
