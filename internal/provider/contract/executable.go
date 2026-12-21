package contract

import (
	"errors"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// ErrAuthenticationBlocked identifies an unavailable native login. It is a
// neutral prerequisite result, separate from provider incompatibility.
var ErrAuthenticationBlocked = errors.New("provider authentication unavailable")

// ValidateOptionalExecutableSHA256 applies the provider executable digest rule
// shared by observations, inspection definitions, and policy details: an
// empty digest means the bytes were not observed; a present digest must be
// valid.
func ValidateOptionalExecutableSHA256(digest string) error {
	if digest == "" {
		return nil
	}
	return taskdigest.ValidateSHA256(digest)
}
