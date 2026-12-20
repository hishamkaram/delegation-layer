package reservation

import (
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

func ValidateAttempt(sequence uint64, subject usecontract.Subject) error {
	if sequence == 0 || subject.Kind != usecontract.SubjectAdmission {
		return taskfault.ErrIdentityMismatch
	}
	return usecontract.ValidateSubject(subject)
}

func Attempt(rootID string, reservation usecontract.Reservation, subject usecontract.Subject) (usecontract.AdmissionAttempt, error) {
	if reservation.Subject != subject {
		return usecontract.AdmissionAttempt{}, taskfault.ErrIdentityMismatch
	}
	attempt := usecontract.AdmissionAttempt{
		RootID: rootID, WorkspaceID: reservation.WorkspaceID,
		TaskID: subject.ID, RequestSHA256: subject.SHA256, Sequence: reservation.Sequence,
	}
	return attempt, attempt.Validate()
}
