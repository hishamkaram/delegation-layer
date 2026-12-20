// Package qualification qualifies checkpoint creation and removal receipts from closed helpers.
package qualification

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

// checkpointOutcome is the qualified verdict of one closed checkpoint helper.
type checkpointOutcome uint8

const (
	checkpointSucceeded checkpointOutcome = iota + 1
	checkpointFailed
	checkpointNotLaunched
	checkpointResultUnavailable
)

// checkpointUnavailableReasons names one record family's unavailable reasons.
type checkpointUnavailableReasons struct{ failed, notLaunched, resultUnavailable string }

var (
	checkpointCreationReasons = checkpointUnavailableReasons{
		failed: checkpointcontract.CheckpointFailed, notLaunched: checkpointcontract.CheckpointNotLaunched, resultUnavailable: checkpointcontract.CheckpointResultUnavailable,
	}
	checkpointRemovalReasons = checkpointUnavailableReasons{
		failed: checkpointcontract.CheckpointRemovalFailed, notLaunched: checkpointcontract.CheckpointRemovalNotLaunched, resultUnavailable: checkpointcontract.CheckpointRemovalResultUnavailable,
	}
)

func (r checkpointUnavailableReasons) reason(outcome checkpointOutcome) string {
	switch outcome {
	case checkpointFailed:
		return r.failed
	case checkpointNotLaunched:
		return r.notLaunched
	case checkpointResultUnavailable:
		return r.resultUnavailable
	case checkpointSucceeded:
		return ""
	}
	return ""
}

// classifyCheckpointCompletion interprets resolved generic acceptance. Its
// unlaunched verdict covers exactly the closures whose worker never ran.
func classifyCheckpointCompletion(proof guardianclosure.ClosureProof, acceptErr error) checkpointOutcome {
	switch {
	case prooferr.DecisionIs(acceptErr, lifetimerecord.ErrLifetimeUnlaunched):
		return checkpointNotLaunched
	case acceptErr == nil && wsclosure.CheckpointQualified(proof):
		return checkpointSucceeded
	case acceptErr == nil || errors.Is(acceptErr, wsresult.ErrOperationResultUnavailable):
		return checkpointResultUnavailable
	default:
		return checkpointFailed
	}
}

// acceptedCheckpointCompletion wraps generic acceptance. Only a resolved
// helper verdict after canonical closure is qualified; pending, storage and
// identity errors are returned unchanged and remain retryable.
func acceptedCheckpointCompletion(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) (guardianclosure.ClosureProof, checkpointOutcome, error) {
	_, proof, acceptErr := wsresult.AcceptedOperation(ctx, store, operation)
	if !wsresult.Resolved(acceptErr) {
		return proof, 0, acceptErr
	}
	if !proof.Closed() {
		return proof, 0, errors.Join(workspace.ErrPending, acceptErr)
	}
	return proof, classifyCheckpointCompletion(proof, acceptErr), nil
}

// QualifyCheckpoint returns the creation's qualified disposition. A stored
// receipt is authoritative and is read before any closure fact is recomputed;
// only its clean absence computes one after canonical closure. A write error
// is returned whole; the next call reads the durable winner.
func QualifyCheckpoint(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) (checkpointcontract.CheckpointReceipt, error) {
	if operation.Request().Kind != workspace.OperationCheckpoint {
		return checkpointcontract.CheckpointReceipt{}, taskfault.ErrIdentityMismatch
	}
	stored, err := operation.CheckpointReceipt(ctx)
	if !task.RecordAbsent(err) {
		return stored, err
	}
	proof, outcome, err := acceptedCheckpointCompletion(ctx, store, operation)
	if err != nil {
		return checkpointcontract.CheckpointReceipt{}, err
	}
	closure := wsclosure.ReceiptEvidence(proof)
	receipt := checkpointcontract.CheckpointReceipt{
		LifetimeClosure: closure.Kind, SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID,
		RequestSHA256: operation.Digest(), Status: checkpointcontract.CheckpointUnavailable, ReasonCode: checkpointCreationReasons.reason(outcome),
		TerminationSHA256: closure.TerminationSHA256, WorkerWaitSHA256: closure.WorkerWaitSHA256, UnlaunchedSHA256: closure.UnlaunchedSHA256,
	}
	if outcome == checkpointSucceeded {
		// The worker reports success only after its candidate is durable, so a
		// qualified success without one is inconsistent evidence.
		candidate, candidateErr := operation.CheckpointCandidate(ctx)
		if task.RecordAbsent(candidateErr) {
			return checkpointcontract.CheckpointReceipt{}, prooferr.Classify(task.ErrEvidenceFault, candidateErr)
		}
		if candidateErr != nil {
			return checkpointcontract.CheckpointReceipt{}, candidateErr
		}
		if err = requireManagedCheckpointTarget(ctx, store, operation.Request(), candidate.Target); err != nil {
			return checkpointcontract.CheckpointReceipt{}, err
		}
		receipt.Status, receipt.Candidate = checkpointcontract.CheckpointCheckpointed, &candidate
	}
	if err = operation.RecordCheckpointReceipt(ctx, receipt); err != nil {
		return checkpointcontract.CheckpointReceipt{}, err
	}
	return receipt, nil
}

// requireManagedCheckpointTarget binds a managed candidate to its workspace's
// immutable source provenance and persisted checkout descriptor, which the
// resource cross-checks with its registration. It needs no physical checkout,
// so history stays qualifiable after release; topology is checked by the
// worker before any effect. An ordinary target is its own source.
func requireManagedCheckpointTarget(ctx context.Context, store *taskdir.Store, request workspace.OperationRequest, target checkpointcontract.CheckpointTarget) (resultErr error) {
	if request.Checkpoint.Kind != workspace.CheckpointManaged {
		return nil
	}
	resource, err := workspaceresource.LoadResource(ctx, store, request.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	source, err := resource.Source(ctx)
	if err != nil {
		return err
	}
	checkout, err := resource.Checkout(ctx)
	if err != nil {
		return err
	}
	if target.Source != source || target.CheckoutRoot != checkout.CheckoutPath || target.AdminDir != checkout.AdminDir {
		return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
	}
	return nil
}

// QualifyRemoval returns one registered attempt's qualified
// disposition with the same stored-first rule. Success is removed while the
// original candidate exists and nothing_to_remove without one; the helper's
// transient ref observation is never the disposition.
func QualifyRemoval(ctx context.Context, store *taskdir.Store, original, removal *workspaceoperation.Operation, attempt checkpointcontract.CheckpointRemovalReference) (checkpointcontract.CheckpointRemovalReceipt, error) {
	stored, err := original.CheckpointRemovalReceipt(ctx, attempt)
	if !task.RecordAbsent(err) {
		return stored, err
	}
	proof, outcome, err := acceptedCheckpointCompletion(ctx, store, removal)
	if err != nil {
		return checkpointcontract.CheckpointRemovalReceipt{}, err
	}
	closure := wsclosure.ReceiptEvidence(proof)
	receipt := checkpointcontract.CheckpointRemovalReceipt{
		LifetimeClosure: closure.Kind, SchemaVersion: task.SchemaVersion, Attempt: attempt,
		Status: checkpointcontract.CheckpointUnavailable, ReasonCode: checkpointRemovalReasons.reason(outcome),
		TerminationSHA256: closure.TerminationSHA256, WorkerWaitSHA256: closure.WorkerWaitSHA256, UnlaunchedSHA256: closure.UnlaunchedSHA256,
	}
	if outcome == checkpointSucceeded {
		receipt.Status, err = checkpointRemovalDisposition(ctx, original)
		if err != nil {
			return checkpointcontract.CheckpointRemovalReceipt{}, err
		}
	}
	if err = original.RecordCheckpointRemovalReceipt(ctx, removal, receipt); err != nil {
		return checkpointcontract.CheckpointRemovalReceipt{}, err
	}
	return receipt, nil
}

func checkpointRemovalDisposition(ctx context.Context, original *workspaceoperation.Operation) (string, error) {
	_, err := original.CheckpointCandidate(ctx)
	if err == nil {
		return checkpointcontract.CheckpointRemoved, nil
	}
	if task.RecordAbsent(err) {
		return checkpointcontract.CheckpointNothingToRemove, nil
	}
	return "", err
}

// FinalizeCheckpoint publishes the qualified disposition of a completed
// ordinary creation or removal attempt, which own no workspace use. It never
// registers, submits or redrives work; an open closure stays pending.
func FinalizeCheckpoint(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) (resultErr error) {
	request := operation.Request()
	switch request.Kind {
	case workspace.OperationCheckpoint:
		_, err := QualifyCheckpoint(ctx, store, operation)
		return err
	case workspace.OperationCheckpointRemove:
		original, err := wsbinding.LoadCheckpointCreation(ctx, store, request.Subject.ID)
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, original.Close()) }()
		attempt, err := wsbinding.RegisteredCheckpointRemoval(ctx, original, operation)
		if err != nil {
			return err
		}
		_, err = QualifyRemoval(ctx, store, original, operation, attempt)
		return err
	default:
		return taskfault.ErrIdentityMismatch
	}
}
