package successorguard

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
)

// The guarded predecessor owns the execution constraint. A caller may repeat
// its value, but may neither retarget it nor retain mutable ownership of it.
func Binding(saved, requested *taskconnector.ConnectorContext) (*taskconnector.ConnectorContext, error) {
	if saved == nil {
		return nil, fmt.Errorf("guarded predecessor has no connector context: %w", task.ErrRequestConflict)
	}
	if requested != nil && !sameGuardedContinuationContext(*saved, *requested) {
		return nil, fmt.Errorf("guarded continuation must preserve the saved connector context: %w", task.ErrRequestConflict)
	}
	return saved.Clone(), nil
}

func sameGuardedContinuationContext(saved, requested taskconnector.ConnectorContext) bool {
	if saved.RootToken != requested.RootToken || saved.Project != requested.Project {
		return false
	}
	if !saved.DevicePath.Equal(requested.DevicePath) {
		return false
	}
	if saved.WorkspaceConstraint == nil || requested.WorkspaceConstraint == nil {
		return saved.WorkspaceConstraint == requested.WorkspaceConstraint
	}
	return *saved.WorkspaceConstraint == *requested.WorkspaceConstraint
}

func Validate(request dispatchrequest.DispatchRequest, selection *connectorselect.TaskSelection, successorID string) error {
	if selection == nil {
		return nil
	}
	if err := selection.Validate(); err != nil {
		return err
	}
	if selection.SpecSHA256 == "" {
		return errors.New("guarded continuation requires the expected predecessor spec SHA256")
	}
	if successorID == "" || successorID == request.TaskID {
		return errors.New("guarded continuation requires a distinct caller-selected successor task ID")
	}
	if request.Origin == nil {
		return errors.New("guarded continuation requires a fresh successor origin")
	}
	if err := taskorigin.ValidateGatewayOrigin(*request.Origin); err != nil {
		return err
	}
	prior := selection.Origin
	if request.Origin.GatewayID == prior.GatewayID && request.Origin.AdmissionGeneration == prior.AdmissionGeneration && request.Origin.OperationID == prior.OperationID {
		return task.ErrRequestConflict
	}
	return nil
}
