package retirementbinding

import (
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
)

func Validate(record *taskretirement.TaskRetirementRecord, rootID, id string) error {
	if err := taskretirement.ValidateTaskRetirementRecord(record); err != nil {
		return err
	}
	if record.RootID != rootID || record.TaskID != id {
		return taskfault.ErrIdentityMismatch
	}
	kind := executionclosure.ConnectorClosureKind(record.ClosureKind)
	switch kind {
	case executionclosure.ConnectorClosureRegisteredNative, executionclosure.ConnectorClosureRegisteredRecovered, executionclosure.ConnectorClosureLegacyPreviousBoot, executionclosure.ConnectorClosureUnregisteredRecovered, executionclosure.ConnectorClosureNeverStarted:
	default:
		return fmt.Errorf("%w: task retirement closure kind %q", taskfault.ErrInvalidEnum, record.ClosureKind)
	}
	if (kind == executionclosure.ConnectorClosureNeverStarted) != (record.Publication == taskretirement.TaskRetirementNeverStarted) {
		return fmt.Errorf("%w: task retirement publication contradicts closure", task.ErrEvidenceFault)
	}
	return nil
}

func LifetimeClosedAt(evidence lifetimeclosure.LifetimeEvidence) (time.Time, error) {
	var times []string
	if evidence.WorkerWait != nil {
		times = append(times, evidence.WorkerWait.ObservedAt)
	}
	if evidence.Termination != nil {
		times = append(times, evidence.Termination.ObservedAt)
	}
	return LatestTimestamp(times...)
}

func LatestTimestamp(values ...string) (time.Time, error) {
	var latest time.Time
	for _, value := range values {
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("closure timestamp: %w", err))
		}
		if parsed.After(latest) {
			latest = parsed
		}
	}
	if latest.IsZero() {
		return time.Time{}, fmt.Errorf("%w: closure has no timestamp", task.ErrEvidenceFault)
	}
	return latest, nil
}
