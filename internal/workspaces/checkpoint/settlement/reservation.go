// Package settlement authenticates and closes the exact reservation of a managed checkpoint.
package settlement

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// SettleManagedUse closes a managed checkpoint's reservation. The
// use owner authenticates the operation it reserved, repairs a missing
// resource reference from the canonical request, publishes the qualified
// disposition and closes that same reservation without any capture work.
func SettleManagedUse(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation, operation *workspaceoperation.Operation, deps wssubmission.OperationOptions) error {
	request := operation.Request()
	if err := RequireManagedReservation(resource, reservation, operation); err != nil {
		return err
	}
	if err := wsbinding.ValidateStored(ctx, store, operation); err != nil {
		return err
	}
	if err := resource.RecordOperation(ctx, request); err != nil {
		return err
	}
	if _, err := qualification.QualifyCheckpoint(ctx, store, operation); err != nil {
		if wspending.PendingError(err) {
			return errors.Join(err, wssubmission.ScheduleExistingOperation(ctx, store, operation, deps))
		}
		return err
	}
	return resource.CloseReservation(ctx, reservation, "operation-completed", "")
}

// RequireManagedReservation binds reservation to operation's full
// subject, its managed checkpoint request and resource's workspace.
func RequireManagedReservation(resource *workspaceresource.Resource, reservation usecontract.Reservation, operation *workspaceoperation.Operation) error {
	request := operation.Request()
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: request.OperationID, SHA256: operation.Digest()}
	if reservation.Subject != subject || request.WorkspaceID != resource.Request().WorkspaceID ||
		request.Checkpoint == nil || request.Checkpoint.Kind != workspace.CheckpointManaged {
		return task.ErrEvidenceFault
	}
	return nil
}
