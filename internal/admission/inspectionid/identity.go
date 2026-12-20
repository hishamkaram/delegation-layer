package inspectionid

import (
	"context"
	"errors"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// The resource reservation is the only admission-attempt authority. Every
// logical-task consumer resolves it here; queue workers already carry the
// resolved identity and load their exact journal directly.
func OperationID(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord) (string, error) {
	return operationID(ctx, store, request, workspaceresource.LoadResource)
}

// OperationReportID resolves the same identity as a report: the reservation
// is read without a durability proof, so the answer authorizes no durable
// change and no proof can fail here.
func OperationReportID(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord) (string, error) {
	return operationID(ctx, store, request, workspaceresource.LoadResourceReport)
}

func operationID(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, load func(context.Context, *taskdir.Store, string) (*workspaceresource.Resource, error)) (identity string, resultErr error) {
	if store == nil || request.RootID != store.RootID {
		return "", taskfault.ErrIdentityMismatch
	}
	if request.Workspace == nil {
		return request.TaskID, recordid.ValidateTaskID(request.TaskID)
	}
	binding := request.Workspace
	resource, err := load(ctx, store, binding.ID)
	if err != nil {
		return "", prooferr.Classify(task.ErrEvidenceFault, err)
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	attempt, err := resource.ResolveAdmissionAttempt(ctx, binding.Reservation, usecontract.Subject{
		Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: binding.RequestSHA256,
	})
	if err != nil {
		return "", err
	}
	return attempt.InspectionOperationID()
}

func LoadInspectionOperationContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord) (*inspectionop.Operation, error) {
	id, err := OperationID(ctx, store, request)
	if err != nil {
		return nil, err
	}
	return inspectionop.LoadOperationContext(ctx, store, id)
}
