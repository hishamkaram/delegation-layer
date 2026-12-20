package cleanup

import (
	"context"
	"errors"
	"os"
	"sync"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (c *Cleanup) authorizeCandidates(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, candidates []privateCleanupCandidate) (plan pueue.PrivateQueueCleanupPlan, resultErr error) {
	decisions := make([]privateCleanupDecision, len(candidates))
	work := make(chan int, len(candidates))
	for index := range candidates {
		work <- index
	}
	close(work)
	workers := min(len(candidates), privateQueueAuthorizationWorkers)
	removable := c.removalGate()
	var groupWorkers sync.WaitGroup
	groupWorkers.Add(workers)
	for range workers {
		go func() {
			defer groupWorkers.Done()
			for index := range work {
				if ctx.Err() != nil {
					return
				}
				candidate := candidates[index]
				if candidate.settling {
					err := c.inspectSettlingInspection(ctx, store, group, candidate.taskID, candidate.job)
					decisions[index].settling = err == nil
					decisions[index].fault = cleanup.UnprovenCandidate(candidate.job, err)
					continue
				}
				err := c.inspectEndedJob(ctx, store, group, candidate.job, endedTaskPublished, scanread.Record, removable)
				decisions[index].remove = err == nil
				decisions[index].fault = cleanup.UnprovenCandidate(candidate.job, err)
			}
		}()
	}
	groupWorkers.Wait()
	var faults []error
	for index, candidate := range candidates {
		if decisions[index].remove {
			plan.RemoveIDs = append(plan.RemoveIDs, candidate.job.ID)
		}
		plan.Settling = plan.Settling || decisions[index].settling
		if decisions[index].fault != nil {
			faults = append(faults, decisions[index].fault)
		}
	}
	return plan, errors.Join(append(faults, ctx.Err())...)
}

func (c *Cleanup) inspectSettlingInspection(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, taskID string, job queuestatus.Job) (resultErr error) {
	if found, err := c.workspace(ctx, store, group, taskID, job, taskdir.ProveControlReads); found || err != nil {
		return err
	}
	operation, err := inspectionop.LoadOperationContext(ctx, store, taskID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if err = validateLegacyEndedInspectionBinding(ctx, store, group, operation, taskID, job); err != nil {
		return err
	}
	terminal, decisionErr := c.inspection.RecordedTerminal(ctx, operation)
	if !terminal {
		if decisionErr != nil {
			return decisionErr
		}
		return os.ErrNotExist
	}
	return decisionErr
}

// authorizePrivateSuccessfulCleanup selects exact terminal rows using the same
// evidence validator as migration. Active or incomplete records are preserved
// individually; they cannot veto cleanup of an unrelated validated result.
func (c *Cleanup) AuthorizeSuccessfulCleanup(ctx context.Context, stateRoot string, supervisor supervisorref.SupervisorRef, jobs []queuestatus.Job) (plan pueue.PrivateQueueCleanupPlan, resultErr error) {
	if ctx == nil {
		return pueue.PrivateQueueCleanupPlan{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return pueue.PrivateQueueCleanupPlan{}, err
	}
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, stateRoot, predicate.Default())
	if err != nil {
		return pueue.PrivateQueueCleanupPlan{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	group := supervisorgeneration.InspectionGroup(store.RootID, supervisor)
	candidates := privateSuccessfulCleanupCandidates(store.RootID, jobs)
	plan, err = c.authorizeCandidates(ctx, store, group, candidates)
	return plan, err
}
