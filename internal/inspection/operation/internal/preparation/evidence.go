package preparation

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/claimrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Only reports whether a managed operation holds only
// its request and a valid submission claim, which it verifies.
func Only(tx *taskdir.ControlTransaction, request contract.RequestRecord, digest string, deadline time.Time) (bool, error) {
	if request.Binding.WorkerExitProof != contract.WorkerExitProofGuardianWaitV1 {
		return false, nil
	}
	names, err := tx.RecordNames()
	if err != nil {
		return false, err
	}
	for _, name := range names {
		switch name {
		case ".operation.lock", ".lifetime-owner.lock", recordname.Request:
		case recordname.Submission:
			var submission contract.SubmissionRecord
			if err = tx.Read(name, &submission); err != nil {
				return false, err
			}
			createdFloor, floorErr := contract.CanonicalTimestamp("inspection creation", request.CreatedAt)
			if floorErr != nil {
				return false, floorErr
			}
			if err = claimrecord.ValidateOperation(submission, digest, createdFloor, deadline); err != nil {
				return false, err
			}
			if err = tx.Verify(name, submission); err != nil {
				return false, err
			}
		default:
			return false, nil
		}
	}
	return true, nil
}
