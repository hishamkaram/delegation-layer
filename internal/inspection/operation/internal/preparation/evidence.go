package preparation

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/maintenanceclaims"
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
	listing := taskdir.ClassifyControlNames(names, recordname.Request, recordname.Submission)
	if listing.HasSubmission {
		var submission contract.SubmissionRecord
		if err = tx.Read(recordname.Submission, &submission); err != nil {
			return false, err
		}
		createdFloor, floorErr := contract.CanonicalTimestamp("inspection creation", request.CreatedAt)
		if floorErr != nil {
			return false, floorErr
		}
		if err = maintenanceclaims.ValidateSubmission(request.IdentityID(), digest, submission, createdFloor, deadline); err != nil {
			return false, err
		}
		if err = tx.Verify(recordname.Submission, submission); err != nil {
			return false, err
		}
	}
	return !listing.HasOtherRecords, nil
}
