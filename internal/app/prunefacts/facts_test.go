package prunefacts

import (
	"fmt"
	"testing"

	prunefixture "github.com/hishamkaram/delegation-layer/internal/app/prunefacts/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

// TestPruneOccurrenceScheduleAcceptsOnlyReleasedFinalResults reads each
// occurrence back from the scheduler owner. The scheduler rule: unknown,
// closed_without_outcome and active occurrences stay pinned.
func TestPruneOccurrenceScheduleAcceptsOnlyReleasedFinalResults(t *testing.T) {
	state := prunefixture.NewStore(t)
	cases := []struct {
		name string
		spec prunefixture.Occurrence
		want retention.Schedule
	}{
		{"active", prunefixture.Occurrence{}, retention.ScheduleUnresolved},
		{"armed with a final result", prunefixture.Occurrence{Verdict: "committed"}, retention.ScheduleUnresolved},
		{"released without a result", prunefixture.Occurrence{Release: scheduleoccurrence.ReleaseClosed}, retention.ScheduleUnresolved},
		{"released unknown", prunefixture.Occurrence{Verdict: "unknown", Release: scheduleoccurrence.ReleaseClosed}, retention.ScheduleUnresolved},
		{"released closed_without_outcome", prunefixture.Occurrence{Verdict: "closed_without_outcome", Release: scheduleoccurrence.ReleaseClosed}, retention.ScheduleUnresolved},
		{"released committed", prunefixture.Occurrence{Verdict: "committed", Release: scheduleoccurrence.ReleaseClosed}, retention.ScheduleReleasedFinal},
		{"released rejected", prunefixture.Occurrence{Verdict: "rejected", Release: scheduleoccurrence.ReleaseClosed}, retention.ScheduleReleasedFinal},
		{"released not_created", prunefixture.Occurrence{Verdict: "not_created", Release: scheduleoccurrence.ReleaseNotCreated}, retention.ScheduleReleasedFinal},
	}
	specs := make([]prunefixture.Occurrence, len(cases))
	for i := range cases {
		cases[i].spec.TaskID = fmt.Sprintf("%032x", i+1)
		specs[i] = cases[i].spec
	}
	prunefixture.RecordOccurrences(t, state, specs...)
	reader, err := scheduler.OpenOrInitialize(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			occurrence, err := reader.GetOccurrence(t.Context(), tc.spec.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if got := occurrenceSchedule(occurrence); got != tc.want {
				t.Fatalf("occurrenceSchedule(%+v) = %v, want %v", occurrence, got, tc.want)
			}
		})
	}
}
