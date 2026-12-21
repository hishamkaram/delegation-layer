package completionread

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/completionrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/evidenceread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/startproof"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ForMaintenance checks any local records present, including a failed
// worker's result without a completion. This never establishes admission.
func (subject Subject) ForMaintenance(tx *taskdir.ControlTransaction) (*contract.ResultRecord, *contract.CompletionRecord, error) {
	result, err := evidenceread.Optional[contract.ResultRecord](tx, recordname.Result)
	if err != nil {
		return nil, nil, err
	}
	if result != nil {
		if _, err = resultrecord.Validate(*result, subject.Digest, subject.FactsLimit); err != nil {
			return nil, nil, facterr.Evidence(subject.OperationID, recordname.Result, "invalid_evidence_record", err)
		}
	}
	completion, err := evidenceread.Optional[contract.CompletionRecord](tx, recordname.Completion)
	if err != nil {
		return nil, nil, err
	}
	if completion == nil {
		return result, nil, nil
	}
	if result == nil {
		return nil, nil, facterr.Evidence(subject.OperationID, recordname.Result, "missing_evidence_record", task.ErrEvidenceFault)
	}
	if err = completionrecord.Validate(*completion, *result, subject.Digest, subject.CreatedAt, subject.Deadline); err != nil {
		return nil, nil, facterr.Evidence(subject.OperationID, recordname.Completion, "invalid_evidence_record", err)
	}
	completed, err := contract.CanonicalTimestamp("inspection completion", completion.CompletedAt)
	if err != nil {
		return nil, nil, err
	}
	if err = startproof.Require(tx, subject.Digest, subject.Deadline, completed); err != nil {
		return nil, nil, err
	}
	return result, completion, nil
}
