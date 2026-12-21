package cleanup

import (
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

// privateQueueAuthorizationWorkers bounds only the filesystem work used to
// publish queue observations. It does not limit admitted or running tasks.
const privateQueueAuthorizationWorkers = 32

type privateCleanupCandidate struct {
	job      queuestatus.Job
	taskID   string
	settling bool
}

type privateCleanupDecision struct {
	remove   bool
	settling bool
	// fault is the candidate's unproven evidence, which the pass reports.
	fault error
}
