package checkpoint

import (
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspace/contract/closure"
)

// validateCheckpointSuccessClosure requires the default native encoding for a
// checkpoint success, after ValidateClosureEvidence accepted the closure: no
// recovery kind, termination and worker-wait digests, and no unlaunched record.
// A legacy previous-boot closure has no worker wait and cannot record success.
// This checks encoding only; the coordinator qualifies the actual closure kind.
func validateCheckpointSuccessClosure(closure workspaceclosure.ClosureEvidence) error {
	if closure.Kind != "" || closure.UnlaunchedSHA256 != "" || closure.TerminationSHA256 == "" || closure.WorkerWaitSHA256 == "" {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// validateUnavailableReason requires the not-launched reason exactly when the
// closure proves the worker never ran, and otherwise one of the run reasons.
func validateUnavailableReason(reason, notLaunched string, workerMayHaveRun bool, runReasons ...string) error {
	if !workerMayHaveRun {
		if reason != notLaunched {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	for _, allowed := range runReasons {
		if reason == allowed {
			return nil
		}
	}
	return taskfault.ErrIdentityMismatch
}
