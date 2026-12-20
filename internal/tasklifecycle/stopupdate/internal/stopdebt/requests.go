package stopdebt

import (
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// Owed lists the stop requests that target the ended row and
// have no such observation yet. Status reports a recorded observation; only
// writing one proves the evidence it is derived from.
func Owed(records []taskfacts.StopRecord, facts stoprecord.StopObservationFacts) []string {
	var owed []string
	for _, record := range records {
		if record.Request == nil || record.Request.NumericTaskID == nil || *record.Request.NumericTaskID != facts.NumericTaskID {
			continue
		}
		if !stopObservationRecorded(record.Observation, facts) {
			owed = append(owed, record.Request.RequestID)
		}
	}
	return owed
}

// stopObservationRecorded reports whether the stored observation already
// states these facts. A different one is left to the writer, which refuses it.
func stopObservationRecorded(observed *stoprecord.StopObservedRecord, facts stoprecord.StopObservationFacts) bool {
	return observed != nil && observed.NumericTaskID != nil && *observed.NumericTaskID == facts.NumericTaskID &&
		observed.State == facts.State && observed.Terminated == facts.Terminated
}
