// Package binding authenticates immutable helper requests against their originating intent.
package binding

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	journalread "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/journal"
)

// All creation, replay, submission, execution and result consumers use this
// binding. The intent owns the first deadline; explicit retries own their own
// immutable operation request and never replace that intent.
func ValidateActionRequest(ctx context.Context, resource *workspaceresource.Resource, request workspace.OperationRequest) error {
	if request.Kind != workspace.OperationForget {
		return nil
	}
	intent, err := resource.ForgetIntent(ctx)
	if err != nil {
		return err
	}
	subject, err := ForgetSubject(intent)
	if err != nil {
		return err
	}
	if request.WorkspaceID != resource.Request().WorkspaceID || request.Subject != subject {
		return taskfault.ErrIdentityMismatch
	}
	first, err := resource.AssociatedOperation(ctx, ForgetPurpose(intent))
	if err != nil {
		return err
	}
	if first.Kind != workspace.OperationForget || (first.OperationID == request.OperationID && request.Deadline != intent.Deadline) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func ValidateStored(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) error {
	return ValidateWith(ctx, store, operation, journalread.Acting())
}

// ValidateWith authenticates operation's stored request through
// loaders: report loaders check the same records without proving them.
func ValidateWith(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, loaders journalread.Loaders) (resultErr error) {
	request := operation.Request()
	switch request.Kind {
	case workspace.OperationCheckpoint:
		return ValidateCheckpointCreation(request)
	case workspace.OperationCheckpointRemove:
		return validateRegisteredCheckpointRemoval(ctx, store, operation, loaders.Operation)
	case workspace.OperationForget:
	default:
		return nil
	}
	resource, err := loaders.Resource(ctx, store, request.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	return ValidateActionRequest(ctx, resource, request)
}

func ForgetPurpose(intent forgetcontract.ForgetIntent) string {
	return "forget-" + intent.OperationID + ".json"
}

func ForgetSubject(intent forgetcontract.ForgetIntent) (usecontract.Subject, error) {
	data, err := controlrecord.MarshalCanonical(intent)
	if err != nil {
		return usecontract.Subject{}, err
	}
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: intent.OperationID, SHA256: taskdigest.ComputeSHA256(data)}, nil
}
