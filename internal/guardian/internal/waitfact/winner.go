package waitfact

import (
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

// Matches uses the store's create-once equality: an exact
// replay keeps the winner's observation time, so ObservedAt is not compared.
func Matches(record *lifetimerecord.LifetimeWorkerWaitRecord, facts *lifetimefacts.LifetimeWorkerWaitFacts, rootID, taskID string) bool {
	return Valid(record, rootID, taskID) && record.ChildPID == facts.ChildPID &&
		record.WorkerSHA256 == facts.WorkerSHA256 && record.Result == facts.Result &&
		sameOptionalExitCode(record.ExitCode, facts.ExitCode)
}

func Valid(record *lifetimerecord.LifetimeWorkerWaitRecord, rootID, taskID string) bool {
	return record != nil && lifetimerecord.ValidateLifetimeWorkerWaitRecord(record) == nil &&
		record.RootID == rootID && record.TaskID == taskID
}

func sameOptionalExitCode(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
