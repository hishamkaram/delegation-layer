// Package capture settles a reserved workspace use and publishes its qualified capture receipt.
package capture

import (
	"context"
	"errors"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
	wsrecovery "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/recovery"
	checkpointsettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/settlement"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wsforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	releasesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	wstaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

// ReconcileUse is the only use -> capture -> reusable transition.
// Its caller holds the resource use-owner lease. The same path serves success,
// timeout, verification and recovery; no provider lifetime is reopened.
func ReconcileUse(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions) (resultError error) {
	// The existing use owner carries this bounded transaction through receipt
	// publication and reservation closure, independently of a short watcher.
	control, finish := wssubmission.Control(ctx, deps)
	defer finish()
	ctx = control
	reservation, err := resource.Reservation(ctx)
	if task.RecordAbsent(err) {
		return reconcileClosedWorkspaceUse(ctx, store, resource, deps)
	}
	if err != nil {
		return err
	}
	obligation, err := resource.CaptureObligation(ctx, reservation.Sequence)
	if task.RecordAbsent(err) {
		if reservation.Subject.Kind == usecontract.SubjectAdmission {
			return wsrecovery.ReconcileUnlaunchedAdmission(ctx, store, resource, reservation, deps.RecoverInspection)
		}
		handled, restoreErr := restoreWorkspaceCaptureObligation(ctx, store, resource, reservation, deps)
		if restoreErr != nil || handled {
			return restoreErr
		}
		obligation, err = resource.CaptureObligation(ctx, reservation.Sequence)
	}
	if err != nil {
		return err
	}
	if obligation.Predecessor != nil {
		err = workspaceCapturePredecessorClosed(ctx, store, resource, reservation, obligation, deps)
		if task.RecordAbsent(err) && obligation.Predecessor.Kind == usecontract.SubjectTask {
			return wsrecovery.ReconcileUnlaunchedAdmission(ctx, store, resource, reservation, deps.RecoverInspection)
		}
	} else if obligation.Subject != reservation.Subject {
		return taskfault.ErrIdentityMismatch
	} else {
		err = resource.ReleaseCaptureAuthorized(ctx, obligation)
	}
	if err != nil {
		return err
	}
	return runWorkspaceCapture(ctx, store, resource, deps, reservation, obligation)
}

// The use-owner lease excludes a live publisher. Reconstruct only from the
// original typed authorization; a missing follow-up write is not new work.
// handled reports that the reservation's checkpoint use was settled instead,
// which never reads or creates a capture obligation.
func restoreWorkspaceCaptureObligation(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation, deps wssubmission.OperationOptions) (handled bool, resultErr error) {
	if reservation.Subject.Kind != usecontract.SubjectOperation {
		return false, task.ErrEvidenceFault
	}
	operation, err := workspaceoperation.LoadOperation(ctx, store, reservation.Subject.ID)
	if task.RecordAbsent(err) {
		if _, err = resource.ReleaseAction(ctx, reservation.Subject); err != nil {
			return false, prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return false, resource.RecordReleaseCapture(ctx, reservation, reservation.Subject)
	}
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().Kind == workspace.OperationCheckpoint {
		return true, checkpointsettlement.SettleManagedUse(ctx, store, resource, reservation, operation, deps)
	}
	return false, RecordVerificationUse(ctx, resource, reservation, operation)
}

func RecordVerificationUse(ctx context.Context, resource *workspaceresource.Resource, reservation usecontract.Reservation, operation *workspaceoperation.Operation) error {
	request := operation.Request()
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: request.OperationID, SHA256: operation.Digest()}
	if request.WorkspaceID != resource.Request().WorkspaceID || request.Kind != workspace.OperationVerify || reservation.Subject != subject {
		return task.ErrEvidenceFault
	}
	if err := resource.RecordOperation(ctx, request); err != nil {
		return err
	}
	return resource.RecordCaptureObligation(ctx, reservation, subject)
}

func runWorkspaceCapture(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, reservation usecontract.Reservation, obligation usecontract.CaptureObligation) (resultError error) {
	spec := wssubmission.OperationSpec{
		Purpose: obligationrecord.CapturePurpose(reservation.Sequence),
		Kind:    workspace.OperationCapture, Subject: obligation.Subject,
		Budget: time.Duration(obligation.BudgetNanos),
	}
	operation, err := wssubmission.ScheduleOperation(ctx, store, resource, deps, spec, nil)
	defer func() { resultError = errors.Join(resultError, wssubmission.CloseOperation(operation)) }()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return errors.Join(workspace.ErrPending, err)
	}
	receipt, err := recordWorkspaceCapture(ctx, resource, operation.Request(), reservation, func() (workspace.OperationResult, guardianclosure.ClosureProof, error) {
		return wsresult.AcceptedOperation(ctx, store, operation)
	})
	if err != nil {
		return err
	}
	if obligation.Predecessor == nil {
		return releasesettlement.CompleteCapture(ctx, store, resource, deps, receipt)
	}
	return nil
}

// Under the use-owner lease, a proven receipt resumes at reservation closure.
// Only its absence permits accepting the helper result. A failed proof of
// either input leaves the reservation open for a later attempt.
func recordWorkspaceCapture(ctx context.Context, resource *workspaceresource.Resource, request workspace.OperationRequest, reservation usecontract.Reservation, accept func() (workspace.OperationResult, guardianclosure.ClosureProof, error)) (capturecontract.CaptureReceipt, error) {
	receipt, err := resource.CaptureReceipt(ctx, request.OperationID)
	if task.RecordAbsent(err) {
		result, proof, resultErr := accept()
		if !wsresult.Resolved(resultErr) {
			return capturecontract.CaptureReceipt{}, resultErr
		}
		if !proof.Closed() {
			return capturecontract.CaptureReceipt{}, errors.Join(workspace.ErrPending, resultErr)
		}
		receipt, err = BuildCaptureReceipt(ctx, resource, request, result, proof, resultErr)
		if err == nil {
			err = resource.RecordCaptureReceipt(ctx, receipt)
		}
	}
	if err != nil {
		return capturecontract.CaptureReceipt{}, err
	}
	if receipt.Subject != request.Subject {
		return capturecontract.CaptureReceipt{}, taskfault.ErrIdentityMismatch
	}
	if err = resource.CloseReservation(ctx, reservation, receipt.Status, request.OperationID); err != nil {
		return capturecontract.CaptureReceipt{}, err
	}
	return receipt, nil
}

func BuildCaptureReceipt(ctx context.Context, resource *workspaceresource.Resource, request workspace.OperationRequest, result workspace.OperationResult, proof guardianclosure.ClosureProof, resultErr error) (capturecontract.CaptureReceipt, error) {
	closure := wsclosure.ReceiptEvidence(proof)
	receipt := capturecontract.CaptureReceipt{
		LifetimeClosure: closure.Kind, SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: request.OperationID,
		Subject: request.Subject, Status: "unavailable", ReasonCode: "capture_failed",
		TerminationSHA256: closure.TerminationSHA256, WorkerWaitSHA256: closure.WorkerWaitSHA256,
		UnlaunchedSHA256: closure.UnlaunchedSHA256,
	}
	if wsclosure.LaunchedNothing(proof) {
		receipt.ReasonCode = "capture_not_launched"
	} else if errors.Is(resultErr, wsresult.ErrOperationResultUnavailable) {
		receipt.ReasonCode = "capture_result_unavailable"
	}
	if resultErr == nil {
		candidate, candidateErr := resource.CaptureCandidate(ctx, request.OperationID)
		if candidateErr == nil {
			receipt.Status, receipt.ReasonCode, receipt.Candidate, receipt.Artifacts = "captured", "", &candidate, result.Artifacts
		} else if !task.RecordAbsent(candidateErr) {
			return receipt, candidateErr
		}
	}
	return receipt, nil
}

func reconcileClosedWorkspaceUse(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions) error {
	latest, err := resource.LatestReservation(ctx)
	if err != nil && !task.RecordAbsent(err) {
		return err
	}
	if err == nil {
		if err = releasesettlement.ReconcileClosedCapture(ctx, store, resource, deps, latest); err != nil {
			return err
		}
	}
	if err = releasesettlement.ReconcileRemoval(ctx, store, resource, deps, false); err != nil {
		return err
	}
	_, _, err = wsforget.ReconcileForgetOperation(ctx, store, resource, deps, false, 0)
	return err
}

func workspaceCapturePredecessorClosed(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation, obligation usecontract.CaptureObligation, deps wssubmission.OperationOptions) (resultErr error) {
	if obligation.Predecessor == nil {
		return task.ErrEvidenceFault
	}
	subject := *obligation.Predecessor
	switch subject.Kind {
	case usecontract.SubjectTask:
		return workspaceProviderUseClosed(ctx, store, subject)
	case usecontract.SubjectOperation:
		if reservation.Subject != subject || obligation.Subject != subject {
			return task.ErrEvidenceFault
		}
		return workspaceAuxiliaryUseClosed(ctx, store, resource, reservation, subject, deps)
	case usecontract.SubjectAdmission:
		return task.ErrInvalidPermit
	default:
		return taskfault.ErrIdentityMismatch
	}
}

func workspaceProviderUseClosed(ctx context.Context, store *taskdir.Store, subject usecontract.Subject) (resultErr error) {
	td, err := store.OpenTask(subject.ID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	req, _, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	bound, err := wstaskuse.TaskSubject(*req)
	if err != nil {
		return err
	}
	if bound.SHA256 != subject.SHA256 {
		return taskfault.ErrIdentityMismatch
	}
	// Capture publishes the workspace as the closed task left it, so the
	// closure it waits for is proven durable.
	_, err = guardianclosure.ReadDurableClosureProof(ctx, td)
	if guardianclosure.ProofPendingOnly(err) {
		err = workspace.ErrPending
		proven, proofErr := td.ProveUnlaunchedTaskContext(ctx)
		if proofErr != nil {
			return proofErr
		}
		if proven {
			return nil
		}
	}
	return err
}

func workspaceAuxiliaryUseClosed(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reservation usecontract.Reservation, subject usecontract.Subject, deps wssubmission.OperationOptions) (resultErr error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, subject.ID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Digest() != subject.SHA256 {
		return taskfault.ErrIdentityMismatch
	}
	if err = RecordVerificationUse(ctx, resource, reservation, operation); err != nil {
		return err
	}
	_, err = wsclosure.OperationClosed(ctx, operation)
	if wspending.PendingError(err) {
		return errors.Join(err, wssubmission.ScheduleExistingOperation(ctx, store, operation, deps))
	}
	return err
}
