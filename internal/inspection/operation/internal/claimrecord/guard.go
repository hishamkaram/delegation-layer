package claimrecord

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func ValidateOperation(record any, requestSHA string, createdFloor, deadline time.Time) error {
	digest, createdAt, claimErr := claimFields(record)
	if claimErr != nil {
		return claimErr
	}
	if digest != requestSHA {
		return task.ErrEvidenceFault
	}
	return ValidateWindow(createdAt, createdFloor, deadline)
}

// ValidateWindow requires a claim at or after creation and before the deadline.
func ValidateWindow(createdAt string, createdFloor, deadline time.Time) error {
	created, err := contract.CanonicalTimestamp("inspection claim created_at", createdAt)
	if err != nil || created.Before(createdFloor) || !created.Before(deadline) {
		return task.ErrEvidenceFault
	}
	return nil
}

func claimFields(record any) (digest, createdAt string, resultErr error) {
	switch value := record.(type) {
	case contract.SubmissionRecord:
		if err := Validate(value); err != nil {
			return "", "", err
		}
		return value.RequestSHA256, value.CreatedAt, nil
	case *contract.SubmissionRecord:
		if value == nil {
			return "", "", task.ErrEvidenceFault
		}
		if err := Validate(*value); err != nil {
			return "", "", err
		}
		return value.RequestSHA256, value.CreatedAt, nil
	case contract.StartRecord:
		if err := Validate(value); err != nil {
			return "", "", err
		}
		return value.RequestSHA256, value.CreatedAt, nil
	case *contract.StartRecord:
		if value == nil {
			return "", "", task.ErrEvidenceFault
		}
		if err := Validate(*value); err != nil {
			return "", "", err
		}
		return value.RequestSHA256, value.CreatedAt, nil
	default:
		return "", "", task.ErrInvariantFault
	}
}

func Validate(record any) error {
	switch value := record.(type) {
	case contract.SubmissionRecord:
		return contract.ValidateClaimRecord(value.SchemaVersion, value.RequestSHA256, value.CreatedAt)
	case contract.StartRecord:
		return contract.ValidateClaimRecord(value.SchemaVersion, value.RequestSHA256, value.CreatedAt)
	default:
		return task.ErrInvariantFault
	}
}
