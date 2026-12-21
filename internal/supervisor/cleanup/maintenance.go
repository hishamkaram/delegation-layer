package cleanup

import (
	"context"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	quiescencelease "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/lease"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// AssessMaintenance composes queue evidence with every canonical root resource.
// Queue activity remains a separate observation; a rowless live or ambiguous
// resource can block replacement without inventing an active queue row.
func (c *Cleanup) AssessMaintenance(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (maintenancepolicy.MaintenanceAssessment, error) {
	return c.assessMaintenance(ctx, store, binding, jobs, scanread.Observe)
}

// AssessMaintenanceForTransition is AssessMaintenance for the mutating
// migration owner. It applies the same rules and additionally records the
// derived closure memo of each newly proven task, so a repeated transition
// attempt resumes from durable progress instead of re-proving all history.
func (c *Cleanup) AssessMaintenanceForTransition(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (maintenancepolicy.MaintenanceAssessment, error) {
	return c.assessMaintenance(ctx, store, binding, jobs, scanread.Record)
}

func (c *Cleanup) assessMaintenance(parent context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, recording scanread.Mode) (maintenancepolicy.MaintenanceAssessment, error) {
	if parent == nil || store == nil {
		return maintenancepolicy.MaintenanceAssessment{Readiness: "unknown", ActiveWork: maintenancepolicy.QueueActivity(jobs), FirstBlocker: maintenancepolicy.RuntimeMaintenanceBlocker(task.ErrInvalidPermit, false)}, task.ErrInvalidPermit
	}
	ctx, cancel := maintenancepolicy.ObservationContext(parent)
	defer cancel()
	var assessment maintenancepolicy.MaintenanceAssessment
	err := quiescencelease.WithMaintenanceLease(ctx, store, func(locked context.Context) error {
		var queueErr error
		assessment, queueErr = c.inspectMigrationQueue(locked, store, supervisorgeneration.InspectionGroup(store.RootID, binding), jobs, recording)
		rootErr := quiescence.CheckWithLease(locked, store, binding, jobs, recording)
		var combined error
		assessment, combined = maintenancepolicy.Combine(assessment, queueErr, rootErr)
		return combined
	})
	// Mark first: only this observation's own ended context may turn a
	// deadline into an unattributed observation blocker.
	err = maintenancepolicy.MarkInterruption(ctx, err)
	if err != nil && (assessment.Readiness == "" || !maintenancepolicy.MaintenanceBusy(err)) {
		assessment.Readiness = "unknown"
		assessment.ActiveWork = maintenancepolicy.QueueActivity(jobs)
		assessment.FirstBlocker = maintenancepolicy.RuntimeMaintenanceBlocker(err, false)
	}
	return assessment, err
}

// inspectMigrationQueue applies the same evidence rules for status and for
// migration eligibility. It does not recover, record exits or remove rows;
// only the mutating owner's scan proves the closures it accepts durable.
func (c *Cleanup) inspectMigrationQueue(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, jobs []queuestatus.Job, recording scanread.Mode) (maintenancepolicy.MaintenanceAssessment, error) {
	if ctx == nil || store == nil {
		return maintenancepolicy.UnknownMaintenance(task.ErrInvalidPermit, "unknown")
	}
	return maintenancepolicy.InspectQueue(ctx, store.RootID, jobs, func(job queuestatus.Job) error {
		return c.inspectEndedJob(ctx, store, group, job, endedTaskClosedForMigration, recording, nil)
	})
}
