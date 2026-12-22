// Package removal reports an acknowledged cancellation before execution.
// It neither settles the task nor grants authority to act on a queue row.
package removal

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

// Reader validates each reply against its request, submission and receipt.
type Reader interface {
	ReadStopRecords() ([]taskfacts.StopRecord, error)
	ReadUnlaunchedTaskReferenceContext(context.Context) (bool, string, error)
}

// Observe needs both the exact removal and the canonical never-started proof.
// An absent row, a stop request or a reply alone cannot establish this result.
func Observe(ctx context.Context, reader Reader, inspection *taskfacts.TaskInspection, result *projected.Observation) (bool, error) {
	if inspection == nil || !inspection.SubmitExists || inspection.HasPublication() || inspection.StartExists || inspection.StartedExists {
		return false, nil
	}
	records, err := reader.ReadStopRecords()
	if err != nil || !acknowledged(records) {
		return false, err
	}
	proven, _, err := reader.ReadUnlaunchedTaskReferenceContext(ctx)
	if err != nil || !proven {
		return false, err
	}
	result.Inspection = inspection
	result.CancelledBeforeLaunch = true
	result.Admission, result.AdmissionObserved = task.AdmissionAdmitted, true
	result.Liveness, result.LivenessObserved = task.LivenessEnded, true
	result.Stops, result.StopsRead = records, true
	result.Pending, result.Supervisor = "", nil
	return true, nil
}

func acknowledged(records []taskfacts.StopRecord) bool {
	for _, record := range records {
		if record.Request != nil && record.Request.Cause == "user" && record.Reply != nil && record.Reply.Action == "remove" && record.Reply.Acknowledged {
			return true
		}
	}
	return false
}
