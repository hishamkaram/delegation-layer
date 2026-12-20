package recordpath

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// EvidenceFault marks a failed read of listed or referenced startup
// evidence as an evidence fault. An interrupted read did not complete a
// validated observation, so a pure context interruption passes through
// unchanged; callers still own cleanup and retry classification.
func EvidenceFault(err error) error {
	if err == nil || prooferr.ContextInterruptionOnly(err) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, err)
}
