package completionread

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/completionrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/dependency"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/eligibility"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/startproof"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Subject binds the two persisted records to the immutable request.
// The operation owns the enclosing transaction and its proof.
type Subject struct {
	OperationID string
	Digest      string
	CreatedAt   string
	Deadline    time.Time
	FactsLimit  int
}

// Read reads and validates the completed local evidence. It proves
// nothing; a transaction that derives a record from it verifies the records
// it binds.
func (subject Subject) Read(tx *taskdir.ControlTransaction) (contract.ResultRecord, contract.CompletionRecord, error) {
	var result contract.ResultRecord
	var completion contract.CompletionRecord
	if readErr := tx.Read(recordname.Result, &result); readErr != nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, readErr
	}
	if _, validationErr := resultrecord.Validate(result, subject.Digest, subject.FactsLimit); validationErr != nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, validationErr
	}
	if stopErr := eligibility.RejectStopped(tx, result.Reason); stopErr != nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, stopErr
	}
	if readErr := tx.Read(recordname.Completion, &completion); readErr != nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, readErr
	}
	if validationErr := completionrecord.Validate(completion, result, subject.Digest, subject.CreatedAt, subject.Deadline); validationErr != nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, validationErr
	}
	completed, parseErr := contract.CanonicalTimestamp("inspection completion", completion.CompletedAt)
	if parseErr != nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, tx.Refuse(task.ErrEvidenceFault)
	}
	if startedErr := startproof.Require(tx, subject.Digest, subject.Deadline, completed); startedErr != nil {
		// Once the pair exists its start is a required dependency. A
		// missing start must never stand in for a pending completion.
		if task.RecordAbsent(startedErr) {
			startedErr = tx.Refuse(dependency.Classify(startedErr))
		}
		return contract.ResultRecord{}, contract.CompletionRecord{}, startedErr
	}
	return result, completion, nil
}
