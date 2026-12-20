package eligibility

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RejectStopped(tx *taskdir.ControlTransaction, reason contract.ResultReason) error {
	if reason != contract.ResultEligible {
		return nil
	}
	var stop contract.StopRequestRecord
	err := tx.Read(recordname.StopRequest, &stop)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	// A recorded stop refuses eligibility only once the read is proven.
	return tx.Refuse(contract.ErrAdmissionExpired)
}
