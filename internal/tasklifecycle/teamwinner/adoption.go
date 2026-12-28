package teamwinner

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamintent"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamreplay"
)

func Conflict(err error) bool {
	if err == nil {
		return false
	}
	return prooferr.AllErrorCauses(err, func(leaf error) bool {
		return prooferr.DecisionIs(leaf, task.ErrRequestConflict)
	})
}

func RebaseExisting(td *taskdir.TaskDir, candidate *taskspec.TaskRecord, interactionOmitted bool) error {
	if candidate.Team == nil {
		return nil
	}
	old, err := td.RecordedRequest()
	if task.RecordAbsent(err) {
		// No intent is saved to adopt; creation decides whether it can finish.
		return nil
	}
	if err != nil {
		return td.ProvePreparedRefusal(err)
	}
	return teamreplay.Refusal(td, teamintent.Rebase(candidate, interactionOmitted, old))
}

// The losing prepared supervisor/profile has closed before this function runs.
// Only the existing saved-request owner may recover or submit the winner.
func Adopt(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, candidate taskspec.TaskRecord, result dispatchresult.DispatchResult) dispatchresult.DispatchResult {
	td, err := store.OpenTask(candidate.TaskID)
	if err != nil {
		result.Creation.Failure = errors.Join(result.Creation.Failure, err)
		return result
	}
	old, _, err := td.PreparedRecords()
	if err != nil {
		// The creation conflict cannot cover a submission linked later.
		err = td.ProvePreparedRefusal(err)
	} else {
		err = teamreplay.Refusal(td, teamintent.Rebase(&candidate, request.InteractionOmitted, old))
	}
	if err != nil {
		result.Creation.Failure = prooferr.JoinOutcome(result.Creation.Failure, err, td.Close())
		return result
	}
	existing := existingtask.DispatchExistingContext(ctx, existingtask.ExistingTaskOptions{Creation: options.Creation, Selection: request.Selection, RequestedBudget: request.Config.Budget, BriefPath: request.BriefPath}, store, td, candidate)
	result.Record, result.Provider = dispatchresult.RecordCreated, candidate.Provider
	result.Team = candidate.Team.Clone()
	result.Creation, result.Resources, result.Existing = nil, nil, &existing
	return result
}
