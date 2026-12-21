package use

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// AdmissionAttempt is a read-only projection of an existing reservation. The
// resource's monotonic sequence owns attempt identity; no attempt journal or
// mutable current-attempt pointer is introduced.
type AdmissionAttempt struct {
	RootID        string `json:"root_id"`
	WorkspaceID   string `json:"workspace_id"`
	TaskID        string `json:"task_id"`
	RequestSHA256 string `json:"request_sha256"`
	Sequence      uint64 `json:"sequence"`
}

func (attempt AdmissionAttempt) InspectionOperationID() (string, error) {
	if err := attempt.Validate(); err != nil {
		return "", err
	}
	data, err := controlrecord.MarshalCanonical(attempt)
	if err != nil {
		return "", err
	}
	digest := taskdigest.ComputeSHA256(append([]byte("delegation-layer:workspace-admission-inspection:v1\n"), data...))
	return digest[:32], nil
}

func (attempt AdmissionAttempt) ProvisionPurpose() (string, error) {
	if err := attempt.Validate(); err != nil {
		return "", err
	}
	return fmt.Sprintf("provision-%020d.json", attempt.Sequence), nil
}

func (attempt AdmissionAttempt) Validate() error {
	if attempt.Sequence == 0 {
		return taskfault.ErrIdentityMismatch
	}
	return errors.Join(recordid.ValidateRootID(attempt.RootID), recordid.ValidateTaskID(attempt.WorkspaceID),
		recordid.ValidateTaskID(attempt.TaskID), taskdigest.ValidateSHA256(attempt.RequestSHA256))
}
