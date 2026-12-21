package schedulefixture

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func SeedHistory(t *testing.T, store contract.Store, definition contract.Definition) (scheduleoccurrence.Occurrence, time.Time, scheduleoccurrence.Occurrence) {
	t.Helper()
	due := definition.CreatedAt.Add(time.Minute)
	first := scheduleoccurrence.Claim{ScheduleID: definition.ScheduleID, ExpectedCursor: definition.CreatedAt, Due: due, TaskID: strings.Repeat("b", 32), ArmedAt: due}
	if _, err := store.ClaimAndArm(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	observation := scheduleoccurrence.Observation{ObservedAt: due.Add(time.Second), Admission: task.AdmissionAdmitted, Liveness: task.LivenessEnded, Publication: task.PublicationRejected, OutcomeSHA256: strings.Repeat("d", 64), FaultCode: "evidence_fault"}
	if err := store.RecordObservation(t.Context(), scheduleoccurrence.OccurrenceObservation{TaskID: first.TaskID, Observation: observation}); err != nil {
		t.Fatal(err)
	}
	if err := store.Release(t.Context(), scheduleoccurrence.OccurrenceRelease{TaskID: first.TaskID, Release: scheduleoccurrence.Release{ReleasedAt: due.Add(2 * time.Second), Kind: scheduleoccurrence.ReleaseClosed, Ref: strings.Repeat("e", 64)}}); err != nil {
		t.Fatal(err)
	}
	end := due.Add(4 * time.Minute)
	if err := store.RecordSkip(t.Context(), contract.Skip{ScheduleID: definition.ScheduleID, ExpectedCursor: due, Span: contract.SkipSpan{From: due, To: end, Reason: contract.SkipMissedUnavailable}}); err != nil {
		t.Fatal(err)
	}
	last := scheduleoccurrence.Claim{ScheduleID: definition.ScheduleID, ExpectedCursor: end, Due: end.Add(time.Minute), TaskID: strings.Repeat("c", 32), ArmedAt: end.Add(time.Minute)}
	if _, err := store.ClaimAndArm(t.Context(), last); err != nil {
		t.Fatal(err)
	}
	firstRecord, err := store.GetOccurrence(t.Context(), first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	lastRecord, err := store.GetOccurrence(t.Context(), last.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return firstRecord, end, lastRecord
}

func AssertReleased(t *testing.T, row *scheduleview.OccurrenceResponse, first scheduleoccurrence.Occurrence) {
	t.Helper()
	if row == nil || row.TaskID != first.TaskID || row.Reservation != "released" || row.Release == nil || row.Release.Ref != first.Release.Ref || row.Observation.Provenance != "cached" || row.Observation.Publication != "rejected" || row.Observation.ObservedAt == nil || !row.Observation.ObservedAt.Equal(first.Observation.ObservedAt) {
		t.Fatalf("cached rejected data lost: %+v", row)
	}
}
