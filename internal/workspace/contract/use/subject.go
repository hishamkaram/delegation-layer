package use

import (
	"errors"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	SubjectTask      = "task"
	SubjectOperation = "operation"
	SubjectAdmission = "admission"
)

// Subject identifies whose edits a capture observes, without attributing Lead
// verification or release edits to an earlier provider turn.
type Subject struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

func ValidateSubject(subject Subject) error {
	if subject.Kind != SubjectTask && subject.Kind != SubjectOperation && subject.Kind != SubjectAdmission {
		return taskfault.ErrIdentityMismatch
	}
	return errors.Join(recordid.ValidateTaskID(subject.ID), taskdigest.ValidateSHA256(subject.SHA256))
}
