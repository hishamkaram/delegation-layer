// Package queueidentity matches captured Pueue rows. Callers retain the queue
// identity lease through revalidation and any authorized effect.
package queueidentity

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// TaskID distinguishes a foreign label from a malformed managed label.
// The two wire prefixes come from the same identities used to enqueue rows.
func TaskID(label, rootID string) (taskID string, managed, inspectionWorker bool, resultErr error) {
	ordinaryPrefix := protocol.Identity{RootID: rootID}.Label()
	inspectionPrefix := protocol.InspectionIdentity{RootID: rootID}.Label()
	switch {
	case strings.HasPrefix(label, ordinaryPrefix):
		taskID = strings.TrimPrefix(label, ordinaryPrefix)
	case strings.HasPrefix(label, inspectionPrefix):
		taskID = strings.TrimPrefix(label, inspectionPrefix)
		inspectionWorker = true
	default:
		return "", false, false, nil
	}
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return "", true, inspectionWorker, err
	}
	return taskID, true, inspectionWorker, nil
}

// SameTerminalRows requires a single unchanged terminal row for every ID
// and a unique, non-nil label in each snapshot. It grants no removal authority.
func SameTerminalRows(authorized, current queuestatus.QueueSnapshot, ids []int64) bool {
	authorizedLabels := LabelCounts(authorized.Jobs)
	currentLabels := LabelCounts(current.Jobs)
	for _, id := range ids {
		before, beforeCount := uniqueQueueJob(authorized.Jobs, id)
		after, afterCount := uniqueQueueJob(current.Jobs, id)
		if beforeCount != 1 || afterCount != 1 || !SameTerminalJob(before, after) {
			return false
		}
		if before.Label == nil || authorizedLabels[*before.Label] != 1 || currentLabels[*before.Label] != 1 {
			return false
		}
	}
	return true
}

// LabelCounts counts every non-nil label, including empty labels and duplicates.
func LabelCounts(jobs []queuestatus.Job) map[string]int {
	counts := make(map[string]int, len(jobs))
	for _, job := range jobs {
		if job.Label != nil {
			counts[*job.Label]++
		}
	}
	return counts
}

func uniqueQueueJob(jobs []queuestatus.Job, id int64) (queuestatus.Job, int) {
	var matched queuestatus.Job
	count := 0
	for _, job := range jobs {
		if job.ID == id {
			matched = job
			count++
		}
	}
	return matched, count
}

// SameTerminalJob compares a captured ended row to the current row at that numeric ID.
func SameTerminalJob(left, right queuestatus.Job) bool {
	if left.ID != right.ID || left.State != protocol.StateEnded || right.State != protocol.StateEnded ||
		left.Group != right.Group || left.Succeeded != right.Succeeded {
		return false
	}
	if left.Label == nil || right.Label == nil {
		return left.Label == nil && right.Label == nil
	}
	return *left.Label == *right.Label
}
