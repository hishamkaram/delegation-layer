package scheduleread

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulequery"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

// Only store-open failures describe database compatibility. The scheduler
// classifies every joined cause; unknown faults cannot borrow an absence finding.
func openFailure(err error) error {
	if err == nil {
		return nil
	}
	failure := taskread.Classify("scheduler", err)
	switch schedulestorage.CompatibilityOf(err) {
	case schedulestorage.CompatibilityAbsent:
		failure.ReasonCode = "scheduler_not_initialized"
	case schedulestorage.CompatibilityMigrationRequired:
		failure.ReasonCode = "scheduler_migration_required"
	case schedulestorage.CompatibilityNewerSchema:
		failure.ReasonCode = "scheduler_newer_schema"
	case schedulestorage.CompatibilityIncompatible:
		failure.ReasonCode = "scheduler_incompatible"
	case schedulestorage.CompatibilityCompatible, schedulestorage.CompatibilityObservationIncomplete:
		failure.ReasonCode = "scheduler_observation_incomplete"
		if failure.Code == taskread.ControlBusy {
			failure.ReasonCode = "scheduler_busy"
		}
	}
	explain(failure, err, nil)
	return failure
}

// explain gives the schedule owner's text to a failure whose code names no
// cause. A code that does, such as a busy lock, keeps its own.
func explain(failure *taskread.Error, queryErr, closeErr error) {
	if slices.Contains([]taskread.Code{taskread.ObservationFailed, taskread.EvidenceInvalid, taskread.UnsupportedFeature}, failure.Code) {
		failure.Message = schedulequery.Explain(queryErr, closeErr)
	}
}

// Once the store opened, absence names a record, not scheduler initialization.
// A close fault keeps the combined observation incomplete even if lookup failed.
func queryFailure(queryErr, closeErr error) error {
	cause := errors.Join(queryErr, closeErr)
	if cause == nil {
		return nil
	}
	failure := taskread.Classify("scheduler", cause)
	failure.ReasonCode = "scheduler_observation_incomplete"
	if closeErr == nil {
		if pathstate.OnlyMissing(queryErr) {
			failure.ReasonCode = "scheduler_record_not_found"
		} else if failure.Code == taskread.ControlBusy {
			failure.ReasonCode = "scheduler_busy"
		}
	}
	explain(failure, queryErr, closeErr)
	return failure
}
