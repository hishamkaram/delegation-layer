package payload

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// PayloadDescriptor describes an immutable payload file (result.txt or publish.reject).
type PayloadDescriptor struct {
	Basename string `json:"basename"`
	Length   int64  `json:"length"`
	SHA256   string `json:"sha256"`
}

func ValidatePayloadDescriptor(descriptor PayloadDescriptor) error {
	if descriptor.Basename != "result.txt" && descriptor.Basename != "publish.reject" {
		return fmt.Errorf("%w: invalid payload basename %q", task.ErrInvariantFault, descriptor.Basename)
	}
	if descriptor.Length <= 0 {
		return fmt.Errorf("%w: payload must be nonempty", task.ErrInvariantFault)
	}
	if err := taskdigest.ValidateSHA256(descriptor.SHA256); err != nil {
		return fmt.Errorf("payload sha256: %w", err)
	}
	return nil
}
