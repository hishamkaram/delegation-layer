package inspectionqueue

import (
	"context"
	"fmt"

	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ObserveInspectionMaintenanceQueue consumes a complete caller-owned snapshot
// under the existing generation exclusion. Numeric IDs never establish identity.
// Its caller settles the inspection on the result, so the generation match is
// proven before it is returned.
func ObserveInspectionMaintenanceQueue(ctx context.Context, store *taskdir.Store, saved, current supervisorref.SupervisorRef, label string, jobs []queuestatus.Job) (inspectionmaintenance.MaintenanceQueue, error) {
	return Read(ctx, store, saved, current, label, jobs, scanread.Prove)
}

// Read lets a scan that also serves reports pass its own
// recording, so a report issues no barrier.
func Read(ctx context.Context, store *taskdir.Store, saved, current supervisorref.SupervisorRef, label string, jobs []queuestatus.Job, recording scanread.Mode) (inspectionmaintenance.MaintenanceQueue, error) {
	if store == nil || label == "" {
		return inspectionmaintenance.MaintenanceQueue{}, task.ErrInvalidPermit
	}
	matches, err := recording.MaintenanceGenerationMatches(ctx, store.Root, saved, current)
	if err != nil {
		return inspectionmaintenance.MaintenanceQueue{}, err
	}
	if !matches {
		return inspectionmaintenance.MaintenanceQueue{}, taskfault.ErrIdentityMismatch
	}
	queue := inspectionmaintenance.MaintenanceQueue{Label: label, State: inspectionmaintenance.MaintenanceQueueAbsent}
	seen := make(map[int64]bool, len(jobs))
	for _, job := range jobs {
		if job.ID < 0 || seen[job.ID] {
			return inspectionmaintenance.MaintenanceQueue{}, task.ErrEvidenceFault
		}
		seen[job.ID] = true
		if job.Label == nil || *job.Label != label {
			continue
		}
		if queue.State == inspectionmaintenance.MaintenanceQueueEnded {
			return inspectionmaintenance.MaintenanceQueue{}, taskfault.ErrIdentityMismatch
		}
		if job.State == queueprotocol.StateUnknown {
			return inspectionmaintenance.MaintenanceQueue{}, fmt.Errorf("%w: exact inspection queue state is unknown", queueprotocol.ErrUnknown)
		}
		if job.State != queueprotocol.StateEnded {
			return inspectionmaintenance.MaintenanceQueue{}, fmt.Errorf("%w: inspection maintenance requires an ended or absent exact queue label", pueue.ErrPrivateSupervisorMigrationBusy)
		}
		id := job.ID
		queue.State = inspectionmaintenance.MaintenanceQueueEnded
		queue.NumericTaskID = &id
	}
	return queue, ctx.Err()
}
