package creationreport

import (
	"context"
	"errors"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorrefusal"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamwinner"
)

// Project records a creation outcome in the dispatch result. A
// continuation whose inspection worker durably refused a predecessor retired
// during inspection is reported as that predecessor failure instead.
func Project(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, base taskspec.TaskRecord, created taskcreation.CreationResult, gate *resourcegate.Gate, result dispatchresult.DispatchResult) dispatchresult.DispatchResult {
	if priorrefusal.Candidate(request, base, created) {
		pruned, observationErr := priorrefusal.Pruned(ctx, store, base)
		if pruned != nil {
			result.Resources = gate.Current()
			return dispatchresult.Failure(result, dispatchresult.DispatchPredecessor, "resolve-predecessor", pruned)
		}
		created.Failure = errors.Join(created.Failure, observationErr)
	}
	result.Creation = &created
	if created.TaskRecord == taskcreation.CreationRecordCreated {
		result.Team = base.Team.Clone()
	}
	result.Resources = gate.Current()
	if request.ResumeTask == "" && base.Team != nil && created.Submission == nil && created.Stage == taskcreation.CreationRecord && teamwinner.Conflict(created.Err()) {
		return teamwinner.Adopt(ctx, request, options, store, base, result)
	}
	return result
}
