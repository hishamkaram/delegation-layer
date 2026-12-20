package schedulefixture

import (
	"testing"
	"time"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Execution(t *testing.T, sealed bool) (*taskdir.Store, *taskdir.TaskDir, contract.Store, scheduleoccurrence.Occurrence) {
	t.Helper()
	state, td, request := lifecyclefixture.NewAppTestTask(t, sealed)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, state, td) })
	store, err := scheduler.OpenOrInitialize(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	created := time.Now().UTC().Add(-time.Hour)
	definition := contract.Definition{DefinitionHeader: contract.DefinitionHeader{
		ScheduleID: ID, CreatedAt: created, Cron: "* * * * *", Timezone: "UTC",
		Request: schedulerequest.Request{Auto: true, CanonicalCwd: request.CanonicalCwd},
	}, Brief: []byte("brief")}
	if err = store.CreateSchedule(t.Context(), definition); err != nil {
		t.Fatal(err)
	}
	due := created.Add(time.Minute)
	if _, err = store.ClaimAndArm(t.Context(), scheduleoccurrence.Claim{ScheduleID: definition.ScheduleID, ExpectedCursor: created, Due: due, TaskID: td.TaskID, ArmedAt: due}); err != nil {
		t.Fatal(err)
	}
	occurrence, err := store.GetOccurrence(t.Context(), td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return state, td, store, occurrence
}
