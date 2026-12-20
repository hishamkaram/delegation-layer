package contract

import (
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	workspaceuse "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

// Checkpoint selection kinds. There is no default: creation names one.
const (
	CheckpointOrdinary = "ordinary"
	CheckpointManaged  = "managed"
)

// CheckpointSelection chooses the checkout a checkpoint observes. An ordinary
// selection carries the caller's canonical directory and its physical identity.
// A managed selection carries nothing else: the request's WorkspaceID is the
// only workspace identity authority.
type CheckpointSelection struct {
	Kind        string                           `json:"kind"`
	Cwd         string                           `json:"cwd,omitempty"`
	CwdIdentity *workspacepath.DirectoryIdentity `json:"cwd_identity,omitempty"`
}

// validateOperationScope binds each operation kind to its workspace and
// checkpoint selection. Earlier kinds keep their required workspace identity.
func validateOperationScope(request OperationRequest) error {
	switch request.Kind {
	case OperationCheckpoint:
		return validateCheckpointSelection(request.Checkpoint, request.WorkspaceID)
	case OperationCheckpointRemove:
		if request.Checkpoint != nil || request.WorkspaceID != "" || request.Subject.Kind != workspaceuse.SubjectOperation {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	default:
		if request.Checkpoint != nil {
			return taskfault.ErrIdentityMismatch
		}
		return recordid.ValidateTaskID(request.WorkspaceID)
	}
}

func validateCheckpointSelection(selection *CheckpointSelection, workspaceID string) error {
	if selection == nil {
		return taskfault.ErrIdentityMismatch
	}
	switch selection.Kind {
	case CheckpointOrdinary:
		if workspaceID != "" || selection.CwdIdentity == nil || selection.CwdIdentity.Inode == 0 {
			return taskfault.ErrIdentityMismatch
		}
		return workspacepath.ValidateAbsoluteCleanPath(selection.Cwd)
	case CheckpointManaged:
		if selection.Cwd != "" || selection.CwdIdentity != nil {
			return taskfault.ErrIdentityMismatch
		}
		return recordid.ValidateTaskID(workspaceID)
	default:
		return taskfault.ErrIdentityMismatch
	}
}
