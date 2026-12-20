package storefixture

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ID(number int) string { return fmt.Sprintf("%032x", number) }

func Database(t *testing.T) contract.Store {
	t.Helper()
	store, _, _ := DatabaseWithOwner(t)
	return store
}

func DatabaseWithOwner(t *testing.T) (contract.Store, *taskdir.Store, *scheduler.OwnerLease) {
	t.Helper()
	ctx := context.Background()
	taskStore, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := taskStore.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lease, err := scheduler.AcquireOwnerLease(ctx, taskStore)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = lease.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, taskStore)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, taskStore, lease
}

func Definition(number int, created time.Time) contract.Definition {
	return contract.Definition{DefinitionHeader: contract.DefinitionHeader{
		ScheduleID: ID(number), CreatedAt: created, Cron: "* * * * *", Timezone: "UTC",
		Request: schedulerequest.Request{Auto: true, CanonicalCwd: "/work/repository", Config: taskrequest.TaskConfig{Permission: "read-only"}},
	}, Brief: []byte("check the work")}
}

func Create(t *testing.T, store contract.Store, number int, created time.Time) {
	t.Helper()
	if err := store.CreateSchedule(context.Background(), Definition(number, created)); err != nil {
		t.Fatal(err)
	}
}

func History(t *testing.T, store contract.Store, scheduleID string) []contract.HistoryEntry {
	t.Helper()
	result, err := store.History(context.Background(), contract.HistoryPage{ScheduleID: scheduleID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return result.Entries
}

func ClaimPrior(t *testing.T, store contract.Store, number, taskNumber int, created, due time.Time) scheduleoccurrence.Occurrence {
	t.Helper()
	claim := scheduleoccurrence.Claim{ScheduleID: ID(number), ExpectedCursor: created, TaskID: ID(taskNumber), Due: due, ArmedAt: due}
	result, err := store.ClaimAndArm(context.Background(), claim)
	if err != nil || !result.AuthorizesInvocation() {
		t.Fatalf("prior claim: %+v %v", result, err)
	}
	return scheduleoccurrence.ClaimedOccurrence(claim)
}

func AssertSameClaim(t *testing.T, left, right scheduleoccurrence.Claim) {
	t.Helper()
	if left.TaskID != right.TaskID || left.ScheduleID != right.ScheduleID ||
		!left.ExpectedCursor.Equal(right.ExpectedCursor) || !left.Due.Equal(right.Due) || !left.ArmedAt.Equal(right.ArmedAt) {
		t.Fatalf("claim retry changed immutable candidate: %+v -> %+v", left, right)
	}
}

func AssertOwnerHeld(t *testing.T, store *taskdir.Store) {
	t.Helper()
	lease, err := scheduler.AcquireOwnerLease(t.Context(), store)
	if err == nil {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("scheduler owner lease released before its invocation settled")
	}
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("checking held owner lease: %v", err)
	}
}
