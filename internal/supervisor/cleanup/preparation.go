package cleanup

import (
	"context"
	"errors"
	"fmt"
	"log"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Preparation owns durable observations, never removal authority. Its caller
// protects this exact snapshot with queue identity or exclusive bootstrap.
// No supervisor binding, workspace wake, custody filesystem work, or blocking
// lifetime-owner wait is permitted here; a live owner leaves its row for the
// next maintenance pass, and ReleaseInspectionCustody runs after the lease.
func (c *Cleanup) PrepareTerminalEvidence(parent context.Context, root string, supervisor supervisorref.SupervisorRef, jobs []queuestatus.Job) (resultErr error) {
	if parent == nil {
		return task.ErrInvalidPermit
	}
	ctx, cancel := maintenancepolicy.ObservationContext(parent)
	defer cancel()
	defer func() { resultErr = maintenancepolicy.MarkInterruption(ctx, resultErr) }()
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	fenced, err := maintenanceRecoveryFenced(ctx, store, supervisor)
	if err != nil {
		return err
	}
	recoveryErr, candidateFaults := c.prepareCandidates(ctx, store, supervisorgeneration.InspectionGroup(store.RootID, supervisor), jobs, fenced)
	if fenced && ctx.Err() == nil {
		recoveryErr = quiescence.JoinRuntimeObservation(recoveryErr, c.prepareRowlessEvidence(ctx, store, supervisor, jobs))
	}
	return errors.Join(recoveryErr, candidateFaults, ctx.Err())
}

// prepareCandidates prepares each ended inspection row of one capture. A
// fenced failure joins the recovery error; otherwise a candidate whose proof
// failed is returned as a candidate fault, which the pass excludes from every
// later effect, and any other failure is deferred to a later pass. Other
// candidates continue either way.
func (c *Cleanup) prepareCandidates(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, jobs []queuestatus.Job, fenced bool) (recoveryErr, candidateFaults error) {
	for _, candidate := range endedInspectionRows(store.RootID, jobs) {
		if ctx.Err() != nil {
			return recoveryErr, candidateFaults
		}
		err := c.prepareMaintenanceCandidate(ctx, store, group, candidate, fenced)
		if err == nil {
			continue
		}
		switch fault := cleanup.UnprovenCandidate(candidate.job, err); {
		case fenced:
			recoveryErr = quiescence.JoinRuntimeObservation(recoveryErr, err)
		case fault != nil:
			candidateFaults = errors.Join(candidateFaults, fault)
		default:
			c.reportDeferredInspection(candidate.taskID, err)
		}
	}
	return recoveryErr, candidateFaults
}

// endedInspectionRows selects the ended inspection rows whose label is unique
// in one captured snapshot. Evidence preparation and custody release share it.
func endedInspectionRows(rootID string, jobs []queuestatus.Job) []privateCleanupCandidate {
	counts := queueidentity.LabelCounts(jobs)
	rows := make([]privateCleanupCandidate, 0, len(jobs))
	for _, job := range jobs {
		if job.State != queueprotocol.StateEnded || job.Label == nil || counts[*job.Label] != 1 {
			continue
		}
		id, managed, auxiliary, labelErr := queueidentity.TaskID(*job.Label, rootID)
		if labelErr != nil || !managed || !auxiliary {
			continue
		}
		rows = append(rows, privateCleanupCandidate{job: job, taskID: id})
	}
	return rows
}

func (c *Cleanup) PrepareEndedInspectionEvidence(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, id string, job queuestatus.Job) (resultErr error) {
	if found, err := c.workspace(ctx, store, group, id, job, taskdir.ProveControlReads); found || err != nil {
		return err
	}
	operation, err := inspectionop.LoadOperationContext(ctx, store, id)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if err = validateLegacyEndedInspectionBinding(ctx, store, group, operation, id, job); err != nil {
		return err
	}
	if err = c.inspection.ValidateLifetime(ctx, operation, id, job); err != nil {
		// A failed proof is retried by the caller; recovery acts only on
		// lifetime evidence that was read and proven invalid.
		if errors.Is(err, prooferr.ErrUncertainDurability) {
			return err
		}
		if recoveryErr := c.inspection.RecoverLifetime(ctx, operation); recoveryErr != nil {
			return recoveryErr
		}
		if err = c.inspection.ValidateLifetime(ctx, operation, id, job); err != nil {
			return err
		}
	}
	if operation.Request().Binding.WorkerExitProof == inspectioncontract.WorkerExitProofGuardianWaitV1 {
		return nil
	}
	return recordLegacyEndedInspectionExit(ctx, operation, id, job)
}

func maintenanceRecoveryFenced(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef) (bool, error) {
	if pueue.RequireRuntimeRestartBootstrap(ctx, store.Root) != nil {
		return false, ctx.Err()
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return false, err
	}
	upgrade, found, err := upgradeview.Observe(ctx, pin, "")
	if err != nil {
		return false, err
	}
	if found {
		if upgrade.Completed || upgrade.Predecessor != binding {
			return false, taskfault.ErrIdentityMismatch
		}
		return true, nil
	}
	return restartview.Pending(ctx, store.Root)
}

// prepareRowlessEvidence stops at the caller's deadline or cancellation, as
// the runtime observation does, without attributing it to a resource.
func (c *Cleanup) prepareRowlessEvidence(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	inspections, workspaces, err := quiescence.ReadAuxiliaryIDs(ctx, store)
	if err != nil {
		return err
	}
	labels := queueidentity.LabelCounts(jobs)
	var resultErr error
	prepare := func(kind, id string, recover func() error) bool {
		if err := ctx.Err(); err != nil {
			resultErr = quiescence.JoinRuntimeObservation(resultErr, err)
			return false
		}
		label := (queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: id}).Label()
		if labels[label] != 0 {
			return true
		}
		recoverErr := recover()
		if recoverErr == nil {
			return true
		}
		if quiescence.RuntimeInterrupted(ctx, recoverErr) {
			resultErr = quiescence.JoinRuntimeObservation(resultErr, recoverErr)
			return false
		}
		resultErr = quiescence.JoinRuntimeObservation(resultErr, &maintenancepolicy.RuntimeMaintenanceError{Kind: kind, ID: id, Cause: quiescence.RuntimeQuiescenceError(recoverErr)})
		return true
	}
	for _, id := range inspections {
		if !prepare("inspection", id, func() error { return c.recoverRowlessInspection(ctx, store, id, binding, jobs) }) {
			return resultErr
		}
	}
	for _, id := range workspaces {
		if !prepare("workspace_operation", id, func() error {
			if c.workspaceRecovery == nil {
				return task.ErrInvalidPermit
			}
			return c.workspaceRecovery(ctx, store, id)
		}) {
			return resultErr
		}
	}
	return resultErr
}

func (c *Cleanup) reportDeferredInspection(id string, cause error) {
	diagnostic := fmt.Errorf("delegate: terminal inspection %s evidence preparation deferred: %w", id, cause)
	if c.report != nil {
		c.report(diagnostic)
		return
	}
	log.Print(diagnostic)
}

func (c *Cleanup) prepareMaintenanceCandidate(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, candidate privateCleanupCandidate, fenced bool) error {
	if fenced {
		err := c.InspectEndedJob(ctx, store, group, candidate.job)
		if err == nil || errors.Is(err, prooferr.ErrUncertainDurability) || taskdir.CleanupFault(err) || maintenancepolicy.InspectionSettlementPending(err) {
			return err
		}
	}
	return c.PrepareEndedInspectionEvidence(ctx, store, group, candidate.taskID, candidate.job)
}

func (c *Cleanup) recoverRowlessInspection(ctx context.Context, store *taskdir.Store, id string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (resultErr error) {
	err := quiescence.InspectRuntimeInspection(ctx, store, id, true, binding, jobs, scanread.Record)
	if err == nil || errors.Is(err, prooferr.ErrUncertainDurability) || taskdir.CleanupFault(err) || maintenancepolicy.InspectionSettlementPending(err) {
		return err
	}
	if c.inspection == nil {
		return task.ErrInvalidPermit
	}
	operation, err := inspectionop.LoadOperationContext(ctx, store, id)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	return c.inspection.RecoverLifetime(ctx, operation)
}
