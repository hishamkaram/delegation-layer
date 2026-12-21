package stopwatch

import (
	"context"
	"time"

	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopupdate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
)

// Options borrows the polling budget and supervisor for this collection pass.
type Options struct {
	Watch                     time.Duration
	ObserveSupervisor         bool
	Supervisor                superroute.SupervisorOptions
	ReportMaintenanceDeferral func(error)
}

const collectionSupervisorReconcileBackoff = 100 * time.Millisecond

func budgetStopNeedsObservation(records []taskfacts.StopRecord) bool {
	for _, record := range records {
		if record.Request != nil && silencepolicy.IsDeadlineStopCause(record.Request.Cause) && (record.Observation == nil || !record.Observation.Terminated) {
			return true
		}
	}
	return false
}

func reconcileCollectionTimeout(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, options Options, response *projected.Observation) error {
	if ctx == nil {
		return context.Canceled
	}
	records, err := td.ReadStopRecords()
	if err != nil || !budgetStopNeedsObservation(records) || !options.ObserveSupervisor {
		return err
	}
	_, _, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		return err
	}
	observation, reconcileErr := queuereconcile.ReconcileStatus(ctx, root, td, req, meta, spec, metaHash, options.Supervisor, response)
	if response.MaintenanceError != nil && options.ReportMaintenanceDeferral != nil {
		options.ReportMaintenanceDeferral(response.MaintenanceError)
	}
	if reconcileErr != nil {
		return supervisorwait.Resolve(ctx, reconcileErr)
	}

	if err := stopupdate.UpdateStatusStops(ctx, td, response, observation); err != nil {
		// A bounded watch may expire while the durable stop annotation is being
		// written. The next collection pass can retry that annotation; the
		// current pass must remain a pending observation rather than an error.
		if collectionwait.DeferredByExpiry(err) {
			return nil
		}
		return err
	}
	return nil
}

func ReconcileIfActive(ctx context.Context, deadline, nextAttempt time.Time, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, options Options, response *projected.Observation) (time.Time, error) {
	now := time.Now()
	if options.Watch <= 0 || !now.Before(deadline) || now.Before(nextAttempt) {
		return nextAttempt, nil
	}
	watchContext, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	err := reconcileCollectionTimeout(watchContext, root, td, req, meta, options, response)
	return time.Now().Add(collectionSupervisorReconcileBackoff), err
}
