package taskinput

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// NormalizeTaskRecord validates the current execution directories and applies
// request defaults before immutable hashing. Failure leaves the caller unchanged.
func NormalizeTaskRecord(root string, record *taskspec.TaskRecord) error {
	if record == nil {
		return errors.New("nil task record")
	}
	normalized := *record
	if err := taskspec.NormalizeRequestedConfig(&normalized); err != nil {
		return err
	}
	_, cwd, err := config.ValidateDirectories(root, normalized.CanonicalCwd)
	if err != nil {
		return err
	}
	normalized.CanonicalCwd = cwd
	*record = normalized
	return nil
}
