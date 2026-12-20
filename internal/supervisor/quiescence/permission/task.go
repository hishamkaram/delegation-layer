package permission

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	quiescencelease "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/lease"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// InspectTaskMaintenancePermission is an explicit maintenance consumer. It
// never changes successful-cleanup, deletion or generic native-closure policy.
func InspectTaskMaintenancePermission(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, current supervisorref.SupervisorRef, job queuestatus.Job, recording scanread.Mode) (allowed bool, resultErr error) {
	permission := recording.PermissionReader(td)
	record, err := td.ReadOperatorDispositionContext(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if job.Label == nil || job.State != queueprotocol.StateEnded {
		return false, taskfault.ErrIdentityMismatch
	}
	resultErr = quiescencelease.WithMaintenanceLease(ctx, store, func(locked context.Context) error {
		matched, matchErr := recording.MaintenanceGenerationMatches(locked, store.Root, record.Subject.Receipt.SupervisorRef(), current)
		if matchErr != nil {
			return matchErr
		}
		if !matched {
			return taskfault.ErrIdentityMismatch
		}
		allowed, matchErr = permission(locked, taskdisposition.OperatorDispositionQueue{NumericTaskID: job.ID, Label: *job.Label, Ended: true}, processwatch.NativeObservation{})
		return matchErr
	})
	return allowed, resultErr
}
