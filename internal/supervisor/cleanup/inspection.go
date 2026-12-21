package cleanup

import (
	"context"
	"errors"
	"fmt"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/migrationfault"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	dispositionpermission "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/permission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

type endedTaskRequirement uint8

const (
	endedTaskPublished endedTaskRequirement = iota
	endedTaskClosedForMigration
)

// InspectEndedJob validates one ended row's native terminal evidence for a
// mutating owner, so the closure it accepts is proven durable. It never
// consults custody, so migration keeps its pool-free verdict.
func (c *Cleanup) InspectEndedJob(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, job queuestatus.Job) error {
	return c.inspectEndedJob(ctx, store, legacy, job, endedTaskClosedForMigration, scanread.Record, nil)
}

// inspectEndedJob also applies validated, when non-nil, to an ended inspection
// row whose terminal evidence was validated. Other rows never reach it.
func (c *Cleanup) inspectEndedJob(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, job queuestatus.Job, requirement endedTaskRequirement, recording scanread.Mode, validated func(context.Context, *inspectionop.Operation) error) (resultErr error) {
	if store == nil {
		return fmt.Errorf("%w: inspection state store is unavailable", grouprecord.ErrGroupMigrationRequired)
	}
	if legacy.RootID != store.RootID || legacy.Name != (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group() || legacy.ParallelTasks != 1 || supervisorref.ValidateFreshSupervisorRef(legacy.Supervisor) != nil {
		return fmt.Errorf("%w: invalid legacy inspection group binding", grouprecord.ErrGroupMigrationRequired)
	}
	if job.Label == nil {
		return nil
	}
	taskID, managed, inspectionWorker, err := queueidentity.TaskID(*job.Label, store.RootID)
	if err != nil {
		return migrationfault.Group(err, "ended Delegate job label is invalid")
	}
	if !managed {
		return nil
	}
	if inspectionWorker {
		return c.inspectEndedInspection(ctx, store, legacy, taskID, job, requirement, recording, validated)
	}
	return inspectLegacyEndedTask(ctx, store, legacy, taskID, job, requirement, recording)
}

func inspectLegacyEndedTask(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, taskID string, job queuestatus.Job, requirement endedTaskRequirement, recording scanread.Mode) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	td, err := store.OpenTask(taskID)
	if err != nil {
		return migrationfault.Group(err, "ended Delegate task %s could not be reopened", taskID)
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	receipt, err := recording.Receipt(td)
	if err != nil {
		return migrationfault.Group(err, "ended Delegate task %s has no valid supervisor receipt", taskID)
	}
	belongsToGeneration, generationErr := recording.MigrationMatches(store.Root, legacy.Supervisor, receipt.SupervisorRef())
	if generationErr != nil {
		return unreadableEndedGeneration("task", taskID, generationErr)
	}
	if receipt.NumericTaskID != job.ID || receipt.RootID != store.RootID || !belongsToGeneration {
		return fmt.Errorf("%w: ended Delegate task %s supervisor receipt does not match the legacy job", grouprecord.ErrGroupMigrationRequired, taskID)
	}
	result, err := recording.InspectEndedTask(ctx, td)
	if err != nil {
		return migrationfault.Group(err, "ended Delegate task %s could not be inspected", taskID)
	}
	if !result.Terminal() {
		return inspectUnpublishedLegacyTask(ctx, store, td, legacy.Supervisor, job, requirement, recording, result)
	}
	return nil
}

// unreadableEndedGeneration reports why an ended row's supervisor generation
// could not be matched, always with its cause. A generation that cannot be
// read as one of this root's stays a row that needs migration. A match that
// could not be proven durable says nothing about the row's identity, so it is
// returned as the storage fault it is and a retry repeats the proof.
func unreadableEndedGeneration(kind, taskID string, cause error) error {
	if errors.Is(cause, prooferr.ErrUncertainDurability) {
		return fmt.Errorf("ended Delegate %s %s supervisor generation could not be proven: %w", kind, taskID, cause)
	}
	return prooferr.Classify(grouprecord.ErrGroupMigrationRequired, fmt.Errorf("ended Delegate %s %s supervisor generation could not be read: %w", kind, taskID, cause))
}

// Migration preserves the row and task records. Unlike removal, it may proceed
// after canonical native closure without manufacturing a publication outcome.
// The mutating owner migrates on this closure, so it takes the proven one; a
// passive report reads the same records without syncing them.
func inspectClosedUnpublishedTask(ctx context.Context, td *taskdir.TaskDir, recording scanread.Mode) error {
	if err := recording.UnpublishedTaskClosure(ctx, td); err != nil {
		if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, guardianclosure.ErrProofPending) }) {
			return maintenancepolicy.TaskMaintenancePending(td.TaskID, "lifetime_closure_unproven", prooferr.Classify(grouprecord.ErrGroupMigrationBusy, fmt.Errorf("ended Delegate task %s awaits lifetime closure: %w", td.TaskID, err)))
		}
		return migrationfault.Group(err, "ended Delegate task %s closure could not be verified", td.TaskID)
	}
	released, err := td.RunnerLeaseReleased()
	if err != nil {
		return migrationfault.Group(err, "ended Delegate task %s runner lease could not be verified", td.TaskID)
	}
	if !released {
		return maintenancepolicy.TaskMaintenancePending(td.TaskID, "runner_owned", fmt.Errorf("%w: ended Delegate task %s runner remains owned", grouprecord.ErrGroupMigrationBusy, td.TaskID))
	}
	return nil
}

func validateLegacyEndedInspectionEvidence(ctx context.Context, operation *inspectionop.Operation, taskID string, job queuestatus.Job) error {
	result, succeeded, err := operation.ReadWorkerResultContext(ctx)
	managed := operation.Request().Binding.WorkerExitProof == inspectioncontract.WorkerExitProofGuardianWaitV1
	if managed && prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) {
		return nil
	}
	// A failed proof says nothing about the evidence; a retry repeats it.
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return migrationfault.Group(err, "ended Delegate inspection %s terminal evidence could not be proven", taskID)
	}
	if err != nil || (!managed && succeeded != job.Succeeded) || (succeeded && (result == nil || result.Reason != inspectioncontract.ResultEligible)) {
		return migrationfault.Group(prooferr.Classify(task.ErrEvidenceFault, err), "ended Delegate inspection %s has no valid terminal evidence", taskID)
	}
	return nil
}

// validateLegacyEndedInspectionBinding serves the cleanup owners that release
// custody, retain evidence or plan removal on a matching binding, so a match
// with a recorded predecessor generation is proven durable.
func validateLegacyEndedInspectionBinding(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, operation *inspectionop.Operation, taskID string, job queuestatus.Job) error {
	return validateEndedInspectionBinding(ctx, store, legacy, operation, taskID, job, scanread.Prove)
}

// validateEndedInspectionBinding lets a scan that also serves reports pass its
// own recording, so a report issues no barrier.
func validateEndedInspectionBinding(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, operation *inspectionop.Operation, taskID string, job queuestatus.Job, recording scanread.Mode) error {
	request := operation.Request()
	receipt, err := operation.ReceiptContext(ctx)
	if err != nil {
		return migrationfault.Group(err, "ended Delegate inspection %s has no valid supervisor receipt", taskID)
	}
	belongsToGeneration, generationErr := recording.MigrationMatches(store.Root, legacy.Supervisor, request.Binding.Supervisor)
	if generationErr != nil {
		return unreadableEndedGeneration("inspection", taskID, generationErr)
	}
	if receipt.NumericTaskID == nil || *receipt.NumericTaskID != job.ID || job.Group != request.Group || (request.Group != "default" && request.Group != legacy.Name) || !belongsToGeneration {
		return fmt.Errorf("%w: ended Delegate inspection %s supervisor receipt does not match the legacy job", grouprecord.ErrGroupMigrationRequired, taskID)
	}
	return nil
}

func recordLegacyEndedInspectionExit(ctx context.Context, operation *inspectionop.Operation, taskID string, job queuestatus.Job) error {
	if err := operation.RecordWorkerExitContext(ctx, job.ID, job.Succeeded); err != nil {
		return migrationfault.Classify(grouprecord.ErrGroupMigrationBusy, err, "ended Delegate inspection %s worker observation could not be retained", taskID)
	}
	return nil
}

func (c *Cleanup) inspectEndedInspection(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, taskID string, job queuestatus.Job, requirement endedTaskRequirement, recording scanread.Mode, validated func(context.Context, *inspectionop.Operation) error) (resultErr error) {
	if err := validateLegacyEndedInspectionJob(taskID, job); err != nil {
		return err
	}
	if found, err := c.workspace(ctx, store, legacy, taskID, job, recording.ControlReading()); found || err != nil {
		return err
	}
	operation, err := recording.Inspection(ctx, store, taskID)
	if err != nil {
		return migrationfault.Group(err, "ended Delegate inspection %s could not be reopened", taskID)
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if err := validateEndedInspectionBinding(ctx, store, legacy, operation, taskID, job, recording); err != nil {
		return err
	}
	if requirement == endedTaskClosedForMigration {
		// Maintenance eligibility is intentionally separate from deletion's
		// publication, native closure and custody requirements below.
		return quiescence.InspectRuntimeInspection(ctx, store, taskID, false, legacy.Supervisor, []queuestatus.Job{job}, recording)
	}
	if err := c.inspection.ValidateLifetime(ctx, operation, taskID, job); err != nil {
		return err
	}
	if err := validateLegacyEndedInspectionEvidence(ctx, operation, taskID, job); err != nil || validated == nil {
		return err
	}
	return validated(ctx, operation)
}

func inspectUnpublishedLegacyTask(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, binding supervisorref.SupervisorRef, job queuestatus.Job, requirement endedTaskRequirement, recording scanread.Mode, result *taskfacts.TaskInspection) error {
	if requirement == endedTaskClosedForMigration && !result.HasPublication() {
		closureErr := inspectClosedUnpublishedTask(ctx, td, recording)
		if closureErr == nil || !maintenancepolicy.MaintenanceBusy(closureErr) {
			return closureErr
		}
		allowed, dispositionErr := dispositionpermission.InspectTaskMaintenancePermission(ctx, store, td, binding, job, recording)
		// A failed permission proof is retried; the pending closure is no
		// active work beside it.
		if allowed || errors.Is(dispositionErr, prooferr.ErrUncertainDurability) {
			return dispositionErr
		}
		return errors.Join(closureErr, dispositionErr)
	}
	return maintenancepolicy.TaskMaintenancePending(td.TaskID, "publication_pending", fmt.Errorf("%w: ended Delegate task %s is awaiting publication", grouprecord.ErrGroupMigrationBusy, td.TaskID))
}
