package forget

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

func ForgetInventory(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, budget time.Duration) (intent forgetcontract.ForgetIntent, resultErr error) {
	if budget <= 0 {
		return intent, taskfault.ErrIdentityMismatch
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		return intent, err
	}
	intent = forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: id,
		BudgetNanos: int64(budget), Deadline: time.Now().Add(budget).UTC().Format(time.RFC3339Nano),
	}
	source, sourceErr := resource.Source(ctx)
	if sourceErr == nil {
		intent.Refs = []forgetcontract.ForgetRef{{Ref: wscheckout.ManagedBaseRef(store.RootID, resource.Request().WorkspaceID), ExpectedOID: source.BaseOID}}
	} else if !task.RecordAbsent(sourceErr) {
		return intent, sourceErr
	}
	if err = appendWorkspaceCaptureRefs(ctx, resource, &intent); err != nil {
		return intent, err
	}
	if err = appendWorkspaceBaselineRefs(ctx, resource, &intent); err != nil {
		return intent, err
	}
	if err = appendWorkspaceArtifactInventory(ctx, store, resource, &intent); err != nil {
		return intent, err
	}
	sortWorkspaceForgetInventory(&intent)
	return intent, nil
}

func appendWorkspaceCaptureRefs(ctx context.Context, resource *workspaceresource.Resource, intent *forgetcontract.ForgetIntent) error {
	captureIDs, err := resource.CaptureIDs(ctx)
	if err != nil {
		return err
	}
	for _, captureID := range captureIDs {
		candidate, candidateErr := resource.CaptureCandidate(ctx, captureID)
		if candidateErr == nil {
			intent.Refs = append(intent.Refs, forgetcontract.ForgetRef{Ref: candidate.SnapshotRef, ExpectedOID: candidate.TreeOID})
		} else if !task.RecordAbsent(candidateErr) {
			return candidateErr
		}
	}
	return nil
}

// Turn baselines are snapshots like captures: release retains them and only
// the exact forget inventory removes their owned refs.
func appendWorkspaceBaselineRefs(ctx context.Context, resource *workspaceresource.Resource, intent *forgetcontract.ForgetIntent) error {
	baselines, err := resource.TurnBaselines(ctx)
	if err != nil {
		return err
	}
	for _, baseline := range baselines {
		intent.Refs = append(intent.Refs, forgetcontract.ForgetRef{Ref: baseline.Ref, ExpectedOID: baseline.TreeOID})
	}
	return nil
}

func appendWorkspaceArtifactInventory(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, intent *forgetcontract.ForgetIntent) error {
	operationIDs, err := resource.OperationIDs(ctx)
	if err != nil {
		return err
	}
	for _, operationID := range operationIDs {
		operation, loadErr := workspaceoperation.LoadOperation(ctx, store, operationID)
		if loadErr != nil {
			return loadErr
		}
		result, completionErr := workspaceForgetOperationArtifacts(ctx, store, operation)
		closeErr := operation.Close()
		if closeErr != nil {
			return errors.Join(completionErr, closeErr)
		}
		if completionErr != nil {
			if errors.Is(completionErr, workspace.ErrPending) && wspending.PendingError(completionErr) {
				return workspace.ErrBusy
			}
			if !task.RecordAbsent(completionErr) {
				return completionErr
			}
			continue
		}
		for _, artifact := range result.Artifacts {
			if artifact.Omitted == "" {
				intent.Artifacts = append(intent.Artifacts, forgetcontract.ForgetArtifact{OperationID: operationID, Name: artifact.Name, Length: artifact.Length, SHA256: artifact.SHA256})
			}
		}
	}
	return nil
}

func workspaceForgetOperationArtifacts(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) (workspace.OperationResult, error) {
	proof, err := wsclosure.OperationClosed(ctx, operation)
	if err != nil {
		return workspace.OperationResult{}, err
	}
	if proof.UnlaunchedSHA256() != "" {
		return workspace.OperationResult{}, nil
	}
	result, err := operation.Result(ctx)
	if task.RecordAbsent(err) {
		return workspace.OperationResult{}, nil
	}
	if err != nil {
		return workspace.OperationResult{}, err
	}
	for _, artifact := range result.Artifacts {
		if err = wsresult.ValidateArtifact(ctx, store, operation.Request().OperationID, artifact); err != nil {
			// A result whose artifacts do not validate is no result at all.
			return workspace.OperationResult{}, err
		}
	}
	return result, nil
}

func sortWorkspaceForgetInventory(intent *forgetcontract.ForgetIntent) {
	slices.SortFunc(intent.Refs, func(first, second forgetcontract.ForgetRef) int { return strings.Compare(first.Ref, second.Ref) })
	slices.SortFunc(intent.Artifacts, func(first, second forgetcontract.ForgetArtifact) int {
		return strings.Compare(first.OperationID+"/"+first.Name, second.OperationID+"/"+second.Name)
	})
}
