// Package successors decides which tasks continued a given task.
package successors

import (
	"context"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// Reader reads the immutable request a task was created with.
type Reader interface {
	ReadTaskRequestContext(context.Context, string) (*taskspec.TaskRecord, error)
}

// Unverified is a task that used the same conversation but whose request cannot
// be read, so it may or may not have continued the given task.
type Unverified struct {
	TaskID string
	Cause  error
}

// Successors keeps the order of the claimants it was found in.
type Successors struct {
	TaskIDs    []string
	Unverified []Unverified
}

// Find sorts out the claimants of a task's conversation. A claimant continued
// the task only when its own request names that task. A claimant that cannot be
// read stays unverified, unless saved links prove that the given task came
// after it. A missing link ends that proof, so older claimants stay unverified.
// An interrupted caller gets no partial answer.
func Find(ctx context.Context, reader Reader, request *taskspec.TaskRecord, claimants []taskfacts.SessionClaimant) (Successors, error) {
	requests := make(map[string]*taskspec.TaskRecord, len(claimants))
	var found Successors
	var unread []Unverified
	for _, claimant := range claimants {
		if claimant.TaskID == request.TaskID {
			continue
		}
		candidate, err := reader.ReadTaskRequestContext(ctx, claimant.TaskID)
		if ctx.Err() != nil {
			return Successors{}, ctx.Err()
		}
		if err != nil {
			unread = append(unread, Unverified{TaskID: claimant.TaskID, Cause: err})
			continue
		}
		requests[claimant.TaskID] = candidate
		if prior := candidate.PriorSession; prior != nil && prior.PredecessorTaskID == request.TaskID {
			found.TaskIDs = append(found.TaskIDs, claimant.TaskID)
		}
	}
	earlier := ancestors(request, requests)
	for _, candidate := range unread {
		if !earlier[candidate.TaskID] {
			found.Unverified = append(found.Unverified, candidate)
		}
	}
	return found, nil
}

// ancestors follows the saved links back from a task for as long as the linked
// requests are known.
func ancestors(request *taskspec.TaskRecord, known map[string]*taskspec.TaskRecord) map[string]bool {
	earlier := make(map[string]bool)
	for request != nil && request.PriorSession != nil {
		id := request.PriorSession.PredecessorTaskID
		if earlier[id] {
			break
		}
		earlier[id] = true
		request = known[id]
	}
	return earlier
}
