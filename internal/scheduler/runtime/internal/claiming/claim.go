package claiming

import (
	"context"
	"fmt"
	"io/fs"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/tick"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Authority struct {
	Store interface {
		GetSchedule(context.Context, string) (contract.Schedule, error)
		GetOccurrence(context.Context, string) (scheduleoccurrence.Occurrence, error)
		ClaimAndArm(context.Context, scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error)
	}
	Clock     interface{ Now() time.Time }
	NewTaskID func() (string, error)
	Report    func(scheduleoccurrence.Occurrence, string, string)
}

type Candidate struct {
	Claim      scheduleoccurrence.Claim
	Definition contract.Definition
}

func (a Authority) Prepare(ctx context.Context, summary contract.ScheduleSummary, due time.Time) (Candidate, bool, error) {
	id := summary.Header.ScheduleID
	schedule, err := a.Store.GetSchedule(ctx, id)
	if err != nil {
		return Candidate{}, false, fmt.Errorf("scheduler definition %s: %w", id, err)
	}
	if validationErr := contract.ValidateSchedule(schedule); validationErr != nil {
		return Candidate{}, false, validationErr
	}
	if digestErr := contract.VerifyDefinitionDigests(schedule.Definition, summary.Digests); digestErr != nil {
		return Candidate{}, false, digestErr
	}
	if schedule.State != contract.StateEnabled || !schedule.Cursor.Equal(summary.Cursor) {
		return Candidate{}, false, nil
	}
	taskID, err := a.NewTaskID()
	if err != nil {
		return Candidate{}, false, fmt.Errorf("scheduler task identity: %w", err)
	}
	claim := scheduleoccurrence.Claim{
		ScheduleID: id, ExpectedCursor: schedule.Cursor, Due: due,
		TaskID: taskID, ArmedAt: a.Clock.Now().UTC(),
	}
	if validationErr := scheduleoccurrence.ValidateClaim(claim); validationErr != nil {
		return Candidate{}, false, validationErr
	}
	return Candidate{Claim: claim, Definition: schedule.Definition.Clone()}, true, nil
}

func (a Authority) Arm(ctx context.Context, claim scheduleoccurrence.Claim) (bool, error) {
	var failed error // The first try's fault, for a stop that ends the second.
	for attempt := range 2 {
		result, claimErr := a.Store.ClaimAndArm(ctx, claim)
		decision, err := a.resolveClaim(ctx, claim, result, claimErr)
		if err != nil {
			return false, runfailure.Unresolved(failed, err)
		}
		if !decision.retry {
			return decision.invoke, nil
		}
		if attempt == 1 {
			return false, runfailure.StoreError("claim", scheduleoccurrence.ClaimedOccurrence(claim), runfailure.Unresolved(failed, claimErr))
		}
		failed = claimErr
	}
	return false, fmt.Errorf("%w: claim resolution exhausted", task.ErrInvariantFault)
}

type claimDecision struct{ invoke, retry bool }

func (a Authority) resolveClaim(ctx context.Context, claim scheduleoccurrence.Claim, result scheduleoccurrence.ClaimResult, claimErr error) (claimDecision, error) {
	switch result.Outcome {
	case scheduleoccurrence.ClaimNewlyCommitted:
		if claimErr != nil || result.TaskID != claim.TaskID {
			return claimDecision{}, fmt.Errorf("%w: invalid newly committed claim result", task.ErrInvariantFault)
		}
		return claimDecision{invoke: true}, nil
	case scheduleoccurrence.ClaimExisting:
		return claimDecision{}, a.existingClaim(ctx, claim, result.TaskID, claimErr)
	case scheduleoccurrence.ClaimUnknown:
		retry, err := a.resolveUnknown(ctx, claim, claimErr)
		return claimDecision{retry: retry}, err
	default:
		return claimDecision{}, fmt.Errorf("%w: invalid claim outcome", task.ErrInvariantFault)
	}
}

func (a Authority) resolveUnknown(ctx context.Context, claim scheduleoccurrence.Claim, claimErr error) (bool, error) {
	stored, readErr := a.Store.GetOccurrence(ctx, claim.TaskID)
	if prooferr.DecisionIs(claimErr, task.ErrInvariantFault) {
		return false, runfailure.StoreError("claim", scheduleoccurrence.ClaimedOccurrence(claim), claimErr)
	}
	if readErr == nil {
		if !scheduleoccurrence.SameOccurrence(stored, scheduleoccurrence.ClaimedOccurrence(claim)) {
			return false, fmt.Errorf("%w: conflicting claim readback %s", task.ErrInvariantFault, claim.TaskID)
		}
		a.Report(stored, "claim", "uncertain_commit")
		return false, nil // A readback NEVER authorizes dispatch.
	}
	if !runfailure.OnlyCauses(readErr, fs.ErrNotExist) {
		return false, runfailure.StoreError("claim readback", scheduleoccurrence.ClaimedOccurrence(claim), runfailure.Unresolved(claimErr, readErr))
	}
	if claimErr != nil && runfailure.OnlyCauses(claimErr, contract.ErrConflict) {
		_, readErr = a.Store.GetSchedule(ctx, claim.ScheduleID)
		return false, readErr
	}
	if claimErr == nil {
		return false, fmt.Errorf("%w: unknown claim without error", task.ErrInvariantFault)
	}
	if ctx.Err() != nil {
		return false, runfailure.Unresolved(claimErr, ctx.Err())
	}
	now := a.Clock.Now().UTC()
	if !tick.WithinClaimWindow(now, claim.Due) {
		return false, runfailure.StoreError("claim", scheduleoccurrence.ClaimedOccurrence(claim), claimErr)
	}
	return true, nil
}

func (a Authority) existingClaim(ctx context.Context, claim scheduleoccurrence.Claim, taskID string, claimErr error) error {
	if claimErr != nil {
		return runfailure.StoreError("existing claim", scheduleoccurrence.ClaimedOccurrence(claim), claimErr)
	}
	stored, err := a.Store.GetOccurrence(ctx, taskID)
	if err != nil {
		return runfailure.StoreError("existing claim readback", scheduleoccurrence.ClaimedOccurrence(claim), err)
	}
	if stored.ScheduleID != claim.ScheduleID || !stored.Due.Equal(claim.Due) {
		return fmt.Errorf("%w: conflicting existing occurrence %s", task.ErrInvariantFault, taskID)
	}
	return nil
}
