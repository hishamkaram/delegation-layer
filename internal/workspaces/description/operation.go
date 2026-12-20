package description

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

// DescribeOperationReport is DescribeOperation for a report. It reads the
// committed evidence through report handles and settles nothing: it issues no
// durability barrier, and an operation that only an acting caller could
// settle or qualify is described as pending.
func DescribeOperationReport(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string, response *Description) (resultErr error) {
	operation, err := workspaceoperation.LoadOperationReport(ctx, store, operationID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().WorkspaceID != resource.Request().WorkspaceID {
		return taskfault.ErrIdentityMismatch
	}
	if operation.Request().Kind == workspace.OperationCheckpoint {
		receipt, receiptErr := operation.CheckpointReceipt(ctx)
		if task.RecordAbsent(receiptErr) {
			receiptErr = workspace.ErrPending
		}
		return ProjectCheckpointOperation(receipt, receiptErr, response)
	}
	result, err := wsresult.ReportedOperation(ctx, store, operation)
	return ProjectResult(ctx, store, resource, operationID, result, err, response)
}

// ProjectResult adds a previously read result and its retained diagnostic to the view.
// This projection never settles an operation.
func ProjectResult(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string, result workspace.OperationResult, err error, response *Description) error {
	diagnostic := retainedFailureDiagnostic(ctx, store, resource, operationID, result, err)
	return describeOperationResult(store, operationID, result, err, diagnostic, response)
}

// describeOperationResult projects one operation's accepted verdict. A
// failed result derives its next action from its persisted reason, and
// shows its own failure diagnostic, with a path, only when diagnostic is its
// retained descriptor.
func describeOperationResult(store *taskdir.Store, operationID string, result workspace.OperationResult, err error, diagnostic *ArtifactDescription, response *Description) error {
	if errors.Is(err, wsresult.ErrOperationResultUnavailable) {
		response.ReasonCode = "operation_result_unavailable"
	}
	if result.OperationID != "" {
		response.Operation = &result
		response.ReasonCode = result.ReasonCode
		if action := wsresult.FailedOperationNextAction(result.ReasonCode); result.Status == "failed" && action != "" {
			response.NextAction = action
		}
	}
	if errors.Is(err, workspace.ErrPending) && wspending.PendingError(err) {
		response.NextAction = "watch_workspace"
		return nil
	}
	if err != nil {
		if diagnostic != nil && !slices.Contains(response.Artifacts, *diagnostic) {
			response.Artifacts = append(response.Artifacts, *diagnostic)
		}
		return err
	}
	appendArtifactDescriptions(store.Root, operationID, result.Artifacts, response)
	return nil
}

// ProjectCheckpointOperation never projects a generic helper result as a
// checkpoint success; only the qualified receipt describes its outcome.
func ProjectCheckpointOperation(receipt checkpointcontract.CheckpointReceipt, err error, response *Description) error {
	if errors.Is(err, workspace.ErrPending) && wspending.PendingError(err) {
		response.NextAction = "watch_workspace"
		return nil
	}
	if err != nil {
		return err
	}
	response.ReasonCode = receipt.ReasonCode
	return nil
}

// retainedFailureDiagnostic is a failed operation's own error.txt descriptor
// with its path, or nil. The bytes must be positively verified present, by
// length and SHA-256, and outside any committed forget inventory, which may
// remove them; a workspace without a forget intent has none. Omitted,
// absent, unreadable or corrupt bytes, an inventoried diagnostic and an
// unreadable inventory all leave the path unprojected. The workspace's own
// evidence state is unchanged.
func retainedFailureDiagnostic(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operationID string, result workspace.OperationResult, err error) *ArtifactDescription {
	var failure *wsresult.OperationError
	if !errors.As(err, &failure) || result.Status != "failed" {
		return nil
	}
	index := slices.IndexFunc(result.Artifacts, func(artifact artifactcontract.Artifact) bool {
		return artifact.Name == workspace.FailureDiagnosticName && artifact.Omitted == ""
	})
	if index < 0 {
		return nil
	}
	artifact := result.Artifacts[index]
	if store.VerifyWorkspaceArtifact(ctx, operationID, artifact.Name, artifact.Length, artifact.SHA256) != nil {
		return nil
	}
	intent, intentErr := resource.Reporting().ForgetIntent(ctx)
	if !forgetInventoryLeavesArtifact(intent, intentErr, operationID, artifact) {
		return nil
	}
	return &ArtifactDescription{
		Name: artifact.Name, Length: artifact.Length, SHA256: artifact.SHA256, Truncated: artifact.Truncated,
		OperationID: operationID, EvidenceState: "retained",
		Path: filepath.Join(workspaceoperation.ScratchPath(store.Root, operationID), artifact.Name),
	}
}

// forgetInventoryLeavesArtifact reports whether the read forget inventory
// provably does not remove artifact: there is no forget intent, or the
// intent's inventory omits it. An unreadable intent proves nothing.
func forgetInventoryLeavesArtifact(intent forgetcontract.ForgetIntent, intentErr error, operationID string, artifact artifactcontract.Artifact) bool {
	if intentErr != nil {
		return task.RecordAbsent(intentErr)
	}
	return !slices.ContainsFunc(intent.Artifacts, func(forgotten forgetcontract.ForgetArtifact) bool {
		return forgotten.OperationID == operationID && forgotten.Name == artifact.Name
	})
}
