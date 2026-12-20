package operationproof

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// Bound matches the operation to one versioned workspace journal.
func Bound(version int, actual, workspaceID string) bool {
	return version == task.SchemaVersion && actual == workspaceID
}

func ValidateIDs(workspaceID, operationID string) error {
	return errors.Join(recordid.ValidateTaskID(workspaceID), recordid.ValidateTaskID(operationID))
}

// Match ties the terminal receipt to the operation that authorized it.
func Match(authorized, observed string) error {
	if authorized != observed {
		return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
	}
	return nil
}
