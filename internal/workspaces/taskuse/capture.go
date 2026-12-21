package taskuse

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

func RecordTaskCapture(store *taskdir.Store, request taskspec.TaskRecord) error {
	return RecordTaskCaptureContext(context.Background(), store, request)
}

// RecordTaskCaptureContext uses the caller's bounded context while binding the canonical saved request to its capture obligation. The journal
// owns the write and completes accepted staging barriers before returning.
func RecordTaskCaptureContext(parent context.Context, store *taskdir.Store, request taskspec.TaskRecord) (resultErr error) {
	if request.Workspace == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, workspace.DefaultBudget)
	defer cancel()
	resource, err := workspaceresource.LoadResource(ctx, store, request.Workspace.ID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	subject, err := TaskSubject(request)
	if err != nil {
		return err
	}
	previous, previousErr := resource.CaptureObligation(ctx, request.Workspace.Reservation)
	if previousErr == nil {
		if previous.Subject != subject {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	if !task.RecordAbsent(previousErr) {
		return previousErr
	}
	reservation, err := resource.Reservation(ctx)
	if err != nil {
		return err
	}
	if reservation.Sequence != request.Workspace.Reservation || reservation.Subject.Kind != usecontract.SubjectAdmission || reservation.Subject.ID != request.TaskID || reservation.Subject.SHA256 != request.Workspace.RequestSHA256 {
		return taskfault.ErrIdentityMismatch
	}
	return resource.RecordCaptureObligationWithBudget(ctx, reservation, subject, request.Workspace.BudgetNanos)
}
