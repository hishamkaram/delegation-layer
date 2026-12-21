package historical

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/completionread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/evidenceread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/workerrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Historical maintenance accepts independent worker exit, never admission proof.
// Failed workers may retain a valid result-only partial write.
func Exit(tx *taskdir.ControlTransaction, request contract.RequestRecord, evidence lifetimeclosure.LifetimeEvidence, subject completionread.Subject) (bool, error) {
	if request.Binding.WorkerExitProof != "" || evidence.Intent != nil || evidence.Registration != nil {
		return false, nil
	}
	observation, err := workerObservation(tx, subject.Digest)
	if err != nil || observation == nil {
		return false, err
	}
	result, completion, err := subject.ForMaintenance(tx)
	if err != nil {
		return false, err
	}
	return confirmCompletion(tx, observation, result, completion)
}

func confirmCompletion(tx *taskdir.ControlTransaction, observation *contract.WorkerObservationRecord, result *contract.ResultRecord, completion *contract.CompletionRecord) (bool, error) {
	if observation.CompletionSHA256 == "" {
		if observation.State != workerrecord.Failed {
			return false, tx.Refuse(task.ErrEvidenceFault)
		}
		return true, nil
	}
	if err := taskdigest.ValidateSHA256(observation.CompletionSHA256); err != nil {
		return false, err
	}
	if result == nil || completion == nil {
		return false, tx.Refuse(fmt.Errorf("%w: claimed inspection completion is missing", task.ErrEvidenceFault))
	}
	data, err := controlrecord.MarshalCanonical(completion)
	if err != nil {
		return false, err
	}
	if taskdigest.ComputeSHA256(data) != observation.CompletionSHA256 {
		return false, tx.Refuse(task.ErrEvidenceFault)
	}
	if observation.State == workerrecord.Succeeded && result.Reason != contract.ResultEligible {
		return false, tx.Refuse(task.ErrEvidenceFault)
	}
	return true, nil
}

func workerObservation(tx *taskdir.ControlTransaction, digest string) (*contract.WorkerObservationRecord, error) {
	observation, err := evidenceread.Optional[contract.WorkerObservationRecord](tx, recordname.WorkerObservation)
	if err != nil || observation == nil {
		return nil, err
	}
	var receipt contract.ReceiptRecord
	if err = tx.Read(recordname.Receipt, &receipt); err != nil {
		return nil, fmt.Errorf("inspection evidence %s: %w", recordname.Receipt, err)
	}
	if receiptrecord.Validate(receipt, digest) != nil {
		return nil, tx.Refuse(task.ErrEvidenceFault)
	}
	if err = workerrecord.Validate(*observation, receipt, digest); err != nil {
		return nil, tx.Refuse(err)
	}
	return observation, nil
}
