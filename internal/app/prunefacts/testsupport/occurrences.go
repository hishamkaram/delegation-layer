// Package testsupport creates scheduler records for retirement tests.
package testsupport

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// NewStore opens an isolated state root and registers cleanup.
func NewStore(t *testing.T) *taskdir.Store {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}

// Occurrence is one occurrence written through the scheduler store.
// An empty verdict records no cached result; an empty release kind leaves the
// occurrence as the schedule's active reservation.
type Occurrence struct {
	TaskID  string
	Verdict string
	Release scheduleoccurrence.ReleaseKind
}

// RecordOccurrences claims one occurrence per spec, then records its result and release through the store's own API.
func RecordOccurrences(t *testing.T, state *taskdir.Store, specs ...Occurrence) {
	t.Helper()
	store, err := scheduler.OpenOrInitialize(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	results, ok := store.(contract.ReliabilityStore)
	if !ok {
		t.Fatal("scheduler store does not record results")
	}
	created := time.Now().UTC().Add(-time.Hour)
	for i, spec := range specs {
		// Each occurrence has its own schedule: a schedule holds one active
		// reservation at a time.
		armSchedule(t, state.Root, store, fmt.Sprintf("%032x", 0xc000+i), created, spec.TaskID)
		settleOccurrence(t, store, results, created.Add(time.Minute), spec)
	}
}

func armSchedule(t *testing.T, root string, store contract.Store, scheduleID string, created time.Time, taskID string) {
	t.Helper()
	definition := contract.Definition{DefinitionHeader: contract.DefinitionHeader{
		ScheduleID: scheduleID, CreatedAt: created, Cron: "* * * * *", Timezone: "UTC",
		Request: schedulerequest.Request{Auto: true, CanonicalCwd: root},
	}, Brief: []byte("brief")}
	if err := store.CreateSchedule(t.Context(), definition); err != nil {
		t.Fatal(err)
	}
	due := created.Add(time.Minute)
	if _, err := store.ClaimAndArm(t.Context(), scheduleoccurrence.Claim{ScheduleID: scheduleID, ExpectedCursor: created, Due: due, TaskID: taskID, ArmedAt: due}); err != nil {
		t.Fatal(err)
	}
}

// settleOccurrence records the spec's cached result and release.
func settleOccurrence(t *testing.T, store contract.Store, results contract.ReliabilityStore, due time.Time, spec Occurrence) {
	t.Helper()
	if spec.Verdict != "" {
		result := scheduleoccurrence.ResultFact{TaskID: spec.TaskID, ObservedAt: due.Add(time.Second), Verdict: spec.Verdict}
		if spec.Verdict == "committed" || spec.Verdict == "rejected" {
			result.OutcomeSHA256 = strings.Repeat("a", 64)
		}
		if err := results.RecordResult(t.Context(), result); err != nil {
			t.Fatalf("record %s result: %v", spec.Verdict, err)
		}
	}
	if spec.Release == "" {
		return
	}
	release := scheduleoccurrence.Release{ReleasedAt: due.Add(2 * time.Second), Kind: spec.Release, Ref: strings.Repeat("b", 64)}
	if spec.Release == scheduleoccurrence.ReleaseNotCreated {
		release.Ref = "admission_refused"
	}
	if err := store.Release(t.Context(), scheduleoccurrence.OccurrenceRelease{TaskID: spec.TaskID, Release: release}); err != nil {
		t.Fatalf("release %s: %v", spec.TaskID, err)
	}
}
