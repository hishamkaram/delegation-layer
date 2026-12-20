// Package attachment decides which helper requests and references can belong to a workspace.
package attachment

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"
)

func ValidateReference(reference contract.OperationReference, workspaceID, operationID string) error {
	if !operationproof.Bound(reference.SchemaVersion, reference.WorkspaceID, workspaceID) || reference.OperationID != operationID {
		return taskfault.ErrIdentityMismatch
	}
	if err := operationproof.ValidateIDs(reference.WorkspaceID, reference.OperationID); err != nil {
		return err
	}
	if !resourceReferenceKind(reference.Kind) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// resourceReferenceKind lists the operation kinds a workspace reference names.
func resourceReferenceKind(kind string) bool {
	switch kind {
	case contract.OperationProvision, contract.OperationCapture, contract.OperationVerify, contract.OperationRemove, contract.OperationForget,
		contract.OperationCheckpoint:
		return true
	default:
		return false
	}
}

// Allows admits a request only when its reference can be read
// back. A checkpoint is attached only through its managed selection, whose
// WorkspaceID is the workspace identity authority; an ordinary checkpoint and
// a checkpoint removal never belong to a workspace resource.
func Allows(operation contract.OperationRequest, workspaceID string) bool {
	if operation.WorkspaceID != workspaceID {
		return false
	}
	if operation.Kind == contract.OperationCheckpoint && (operation.Checkpoint == nil || operation.Checkpoint.Kind != contract.CheckpointManaged) {
		return false
	}
	return resourceReferenceKind(operation.Kind)
}

func Reference(operation contract.OperationRequest) contract.OperationReference {
	return contract.OperationReference{
		SchemaVersion: task.SchemaVersion,
		WorkspaceID:   operation.WorkspaceID,
		OperationID:   operation.OperationID,
		Kind:          operation.Kind,
	}
}
