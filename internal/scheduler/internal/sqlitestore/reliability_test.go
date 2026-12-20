package sqlitestore

import (
	"strings"
	"testing"
	"time"

	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

func recordReliabilityOccurrence(t *testing.T, s *Store, id string, cursor, due int64, verdict, code string) {
	t.Helper()
	ctx := testContext(t)
	if result, err := s.ClaimAndArm(ctx, testClaim(testScheduleID, id, cursor, due)); err != nil || !result.AuthorizesInvocation() {
		t.Fatalf("claim: %+v %v", result, err)
	}
	f := scheduleoccurrence.ResultFact{TaskID: id, ObservedAt: at(due + 1), Verdict: verdict, Code: code}
	if verdict == "committed" || verdict == "rejected" {
		f.OutcomeSHA256 = strings.Repeat("a", 64)
	}
	if err := s.RecordResult(ctx, f); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, scheduleoccurrence.OccurrenceRelease{TaskID: id, Release: scheduleoccurrence.Release{ReleasedAt: at(due + 1), Kind: scheduleoccurrence.ReleaseNotCreated, Ref: "test_absent"}}); err != nil {
		t.Fatal(err)
	}
}

func TestHealthTracksDueOrderUnknownGapsAndHookEpisode(t *testing.T) {
	s, _ := initializedStore(t)
	d := testDefinition(testScheduleID)
	d.Hook = &schedulehookcontract.FailureHook{Executable: "/installed/hook", Threshold: 2, Timeout: time.Second}
	if err := s.CreateSchedule(testContext(t), d); err != nil {
		t.Fatal(err)
	}
	requireStoredHook(t, s, d.Hook)

	recordReliabilityOccurrence(t, s, testTaskID, 1000, 1100, "unknown", "")
	recordReliabilityOccurrence(t, s, otherTaskID, 1100, 1200, "not_created", "admission_failed")
	h, err := s.Health(testContext(t), testScheduleID, at(2000))
	if err != nil || h.Complete || h.ConsecutiveNonCommitted != 1 {
		t.Fatalf("unknown gap hidden: %+v %v", h, err)
	}
	requireNoNotice(t, s, "c", 1300)
	requireReliabilityWrite(t, s.RecordResult(testContext(t), scheduleoccurrence.ResultFact{TaskID: testTaskID, ObservedAt: at(1400), Verdict: "not_created", Code: "admission_failed"}))
	n, err := s.ClaimNotification(testContext(t), testScheduleID, strings.Repeat("c", 32), at(1401))
	if err != nil || n == nil || n.StreakCount != 2 {
		t.Fatalf("missing threshold notice %+v %v", n, err)
	}
	requireReliabilityWrite(t, s.FinishNotification(testContext(t), n.EventID, "failed"))
	requireNoNotice(t, s, "d", 1402)
	committed := strings.Repeat("e", 32)
	recordReliabilityOccurrence(t, s, committed, 1200, 1500, "committed", "")
	n, err = s.ClaimNotification(testContext(t), testScheduleID, strings.Repeat("f", 32), at(1502))
	if err != nil || n == nil || n.Kind != "recovery" {
		t.Fatalf("missing recovery %+v %v", n, err)
	}
	requireNoNotice(t, s, "1", 1503)
	// Older committed evidence never replaces the newest due committed occurrence.
	requireReliabilityWrite(t, s.RecordResult(testContext(t), scheduleoccurrence.ResultFact{TaskID: testTaskID, ObservedAt: at(1600), Verdict: "committed", OutcomeSHA256: strings.Repeat("b", 64)}))
	h, err = s.Health(testContext(t), testScheduleID, at(2000))
	if err != nil || !h.Complete || h.LastCommitted.TaskID != committed || h.ConsecutiveNonCommitted != 0 {
		t.Fatalf("due order drift %+v %v", h, err)
	}
}

func requireReliabilityWrite(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireNoNotice(t *testing.T, s *Store, event string, now int64) {
	t.Helper()
	n, err := s.ClaimNotification(testContext(t), testScheduleID, strings.Repeat(event, 32), at(now))
	if err != nil || n != nil {
		t.Fatalf("unexpected notice %+v %v", n, err)
	}
}

func requireStoredHook(t *testing.T, s *Store, want *schedulehookcontract.FailureHook) {
	t.Helper()
	got, err := s.GetSchedule(testContext(t), testScheduleID)
	if err != nil || got.Definition.Hook == nil || *got.Definition.Hook != *want {
		t.Fatalf("full hook not hydrated %+v %v", got, err)
	}
	page, err := s.ListSchedules(testContext(t), contract.SchedulePage{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Schedules[0].Header.Hook == nil || *page.Schedules[0].Header.Hook != *want {
		t.Fatal("summary hook not hydrated")
	}
}
