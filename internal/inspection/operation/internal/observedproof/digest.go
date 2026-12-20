package observedproof

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/completionread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Digest returns the digest of the completion a worker
// observation binds, leaving the completion to be proven before the write. A
// failed worker may have no completion; a succeeded one must have an eligible
// one.
func Digest(tx *taskdir.ControlTransaction, subject completionread.Subject, succeeded bool) (string, error) {
	result, completion, err := subject.Read(tx)
	if err != nil {
		if !succeeded && task.RecordAbsent(err) {
			return "", nil
		}
		return "", err
	}
	if succeeded && result.Reason != contract.ResultEligible {
		return "", tx.Refuse(task.ErrEvidenceFault)
	}
	data, marshalErr := controlrecord.MarshalCanonical(completion)
	if marshalErr != nil {
		return "", tx.Refuse(task.ErrEvidenceFault)
	}
	return taskdigest.ComputeSHA256(data), nil
}
