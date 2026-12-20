package workerrecord

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const (
	Succeeded = "succeeded"
	Failed    = "failed"
)

func New(digest, completionSHA256 string, id int64, succeeded bool) contract.WorkerObservationRecord {
	state := Failed
	if succeeded {
		state = Succeeded
	}
	return contract.WorkerObservationRecord{
		SchemaVersion: task.SchemaVersion, RequestSHA256: digest, CompletionSHA256: completionSHA256, NumericTaskID: id, State: state,
	}
}

// Validate binds the observation to a previously validated receipt. The
// caller separately proves the referenced completion, when present.
func Validate(observation contract.WorkerObservationRecord, receipt contract.ReceiptRecord, digest string) error {
	if receipt.NumericTaskID == nil || observation.SchemaVersion != task.SchemaVersion || observation.RequestSHA256 != digest || observation.NumericTaskID < 0 || observation.NumericTaskID != *receipt.NumericTaskID {
		return task.ErrEvidenceFault
	}
	if observation.State != Succeeded && observation.State != Failed {
		return task.ErrEvidenceFault
	}
	return nil
}
