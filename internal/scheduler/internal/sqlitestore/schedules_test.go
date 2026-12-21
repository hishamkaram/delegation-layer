package sqlitestore

import (
	"errors"
	"io/fs"
	"reflect"
	"runtime"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/testsupport/txfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestScheduleRoundTripsAndIDsConflict(t *testing.T) {
	store, _ := initializedStore(t)
	definition := testDefinition(testScheduleID)
	createSchedule(t, store, testScheduleID)
	want, err := contract.InitialSchedule(definition)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.GetSchedule(testContext(t), testScheduleID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("get schedule = %+v, %v; want %+v", got, err, want)
	}
	changed := testDefinition(testScheduleID)
	changed.Brief = []byte("a different brief")
	if err := store.CreateSchedule(testContext(t), changed); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("duplicate schedule err=%v, want ErrConflict", err)
	}
	if again, err := store.GetSchedule(testContext(t), testScheduleID); err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("conflicting create changed the schedule: %+v, %v", again, err)
	}
	if _, err := store.GetSchedule(testContext(t), otherSchedule); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing schedule err=%v, want fs.ErrNotExist", err)
	}
	if _, err := store.GetSchedule(testContext(t), "../not-an-id"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid schedule id err=%v, want a validation error", err)
	}
	invalid := testDefinition(otherSchedule)
	invalid.Brief = nil
	if err := store.CreateSchedule(testContext(t), invalid); err == nil {
		t.Fatal("invalid definition stored")
	}
}

func TestListSchedulesPagesSummaries(t *testing.T) {
	store, _ := initializedStore(t)
	third := "33333333333333333333333333333333"
	for _, id := range []string{third, testScheduleID, otherSchedule} {
		createSchedule(t, store, id)
	}
	first, err := store.ListSchedules(testContext(t), contract.SchedulePage{Limit: 2})
	if err != nil || !first.More || len(first.Schedules) != 2 {
		t.Fatalf("first page %+v, %v", first, err)
	}
	definition := testDefinition(testScheduleID)
	digests, err := contract.DefinitionDigests(definition)
	if err != nil {
		t.Fatal(err)
	}
	want := contract.ScheduleSummary{
		Header: definition.DefinitionHeader, Digests: digests,
		BriefLength: int64(len(definition.Brief)), State: contract.StateEnabled, Cursor: at(1_000),
	}
	if !reflect.DeepEqual(first.Schedules[0], want) || first.Schedules[1].Header.ScheduleID != otherSchedule {
		t.Fatalf("summaries %+v, want first %+v", first.Schedules, want)
	}
	second, err := store.ListSchedules(testContext(t), contract.SchedulePage{AfterScheduleID: otherSchedule, Limit: 2})
	if err != nil || second.More || len(second.Schedules) != 1 || second.Schedules[0].Header.ScheduleID != third {
		t.Fatalf("second page %+v, %v", second, err)
	}
	for _, limit := range []int{0, contract.MaxPageLimit + 1} {
		if _, err := store.ListSchedules(testContext(t), contract.SchedulePage{Limit: limit}); err == nil {
			t.Errorf("limit %d accepted", limit)
		}
	}
}

func TestListSchedulesNeverLoadsTheBrief(t *testing.T) {
	store, root := initializedStore(t)
	createSchedule(t, store, testScheduleID)
	// Same-length brief tampering is caught only by a full read, which proves
	// the list never loaded the brief.
	bypassTrigger(t, root, "schedules_definition_immutable", "UPDATE schedules SET brief = CAST('SUMMARIZE OPEN ISSUES' AS BLOB)")
	if _, err := store.ListSchedules(testContext(t), contract.SchedulePage{Limit: 1}); err != nil {
		t.Fatalf("list read the brief: %v", err)
	}
	if _, err := store.GetSchedule(testContext(t), testScheduleID); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("tampered brief err=%v, want ErrInvariantFault", err)
	}
}

func TestStoredScheduleTamperingIsAnInvariantFault(t *testing.T) {
	cases := map[string]func(t *testing.T, root string){
		"header": func(t *testing.T, root string) {
			bypassTrigger(t, root, "schedules_definition_immutable", "UPDATE schedules SET cron = '* * * * *'")
		},
		"request": func(t *testing.T, root string) {
			bypassTrigger(t, root, "schedules_definition_immutable", "UPDATE schedules SET request_json = CAST('{}' AS BLOB)")
		},
		"state": func(t *testing.T, root string) {
			bypassChecks(t, root, "UPDATE schedules SET state = 'archived'")
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			store, root := initializedStore(t)
			createSchedule(t, store, testScheduleID)
			tamper(t, root)
			if _, err := store.GetSchedule(testContext(t), testScheduleID); !errors.Is(err, task.ErrInvariantFault) {
				t.Errorf("get err=%v, want ErrInvariantFault", err)
			}
			if _, err := store.ListSchedules(testContext(t), contract.SchedulePage{Limit: 1}); !errors.Is(err, task.ErrInvariantFault) {
				t.Errorf("list err=%v, want ErrInvariantFault", err)
			}
		})
	}
}

func TestChangeStateIsACompareAndSet(t *testing.T) {
	store, _ := initializedStore(t)
	createSchedule(t, store, testScheduleID)
	pause := contract.StateChange{ScheduleID: testScheduleID, From: contract.StateEnabled, To: contract.StatePaused}
	if err := store.ChangeState(testContext(t), pause); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if err := store.ChangeState(testContext(t), pause); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("stale pause err=%v, want ErrConflict", err)
	}
	stale := contract.StateChange{
		ScheduleID: testScheduleID, From: contract.StatePaused, To: contract.StateEnabled,
		Resume: &contract.Resume{ExpectedCursor: at(900), From: at(900), To: at(2_000)},
	}
	if err := store.ChangeState(testContext(t), stale); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("stale resume err=%v, want ErrConflict", err)
	}
	requireSchedule(t, store, contract.StatePaused, 1_000)
	requireHistoryLength(t, store, 0)
	resume := contract.StateChange{
		ScheduleID: testScheduleID, From: contract.StatePaused, To: contract.StateEnabled,
		Resume: &contract.Resume{ExpectedCursor: at(1_000), From: at(1_000), To: at(2_000)},
	}
	if err := store.ChangeState(testContext(t), resume); err != nil {
		t.Fatalf("resume: %v", err)
	}
	requireSchedule(t, store, contract.StateEnabled, 2_000)
	requireHistoryLength(t, store, 1)
	remove := contract.StateChange{ScheduleID: testScheduleID, From: contract.StateEnabled, To: contract.StateDeleted}
	if err := store.ChangeState(testContext(t), remove); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := store.ChangeState(testContext(t), remove); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("repeated delete err=%v, want ErrConflict", err)
	}
	requireSchedule(t, store, contract.StateDeleted, 2_000)
	missing := contract.StateChange{ScheduleID: otherSchedule, From: contract.StateEnabled, To: contract.StatePaused}
	if err := store.ChangeState(testContext(t), missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing schedule err=%v, want fs.ErrNotExist", err)
	}
}

func requireSchedule(t *testing.T, store *Store, state contract.State, cursor int64) {
	t.Helper()
	schedule, err := store.GetSchedule(testContext(t), testScheduleID)
	if err != nil || schedule.State != state || !schedule.Cursor.Equal(at(cursor)) {
		t.Fatalf("schedule state %s cursor %v err %v; want %s at %v", schedule.State, schedule.Cursor, err, state, at(cursor))
	}
}

func requireHistoryLength(t *testing.T, store *Store, want int) {
	t.Helper()
	page, err := store.History(testContext(t), contract.HistoryPage{ScheduleID: testScheduleID, Limit: contract.MaxPageLimit})
	if err != nil || len(page.Entries) != want {
		t.Fatalf("history %+v, %v; want %d entries", page, err, want)
	}
}

func TestRecordSkipAdvancesEnabledSchedule(t *testing.T) {
	store, _ := initializedStore(t)
	createSchedule(t, store, testScheduleID)
	seed := historySkip(1_000, 2_000)
	if err := store.RecordSkip(testContext(t), seed); err != nil {
		t.Fatal(err)
	}
	skip := historySkip(2_000, 3_000)
	if err := store.RecordSkip(testContext(t), skip); err != nil {
		t.Fatalf("enabled skip: %v", err)
	}
	requireSchedule(t, store, contract.StateEnabled, 3_000)
	requireSkipHistory(t, store, skip.Span, seed.Span)
}

func TestRecordSkipRequiresEnabledSchedule(t *testing.T) {
	for _, state := range []contract.State{contract.StatePaused, contract.StateDeleted} {
		t.Run(string(state), func(t *testing.T) {
			store, _ := initializedStore(t)
			createSchedule(t, store, testScheduleID)
			seed := historySkip(1_000, 2_000)
			if err := store.RecordSkip(testContext(t), seed); err != nil {
				t.Fatal(err)
			}
			change := contract.StateChange{ScheduleID: testScheduleID, From: contract.StateEnabled, To: state}
			if err := store.ChangeState(testContext(t), change); err != nil {
				t.Fatal(err)
			}
			skip := historySkip(2_000, 3_000)
			err := store.RecordSkip(testContext(t), skip)
			if !errors.Is(err, contract.ErrConflict) {
				t.Errorf("%s skip err=%v, want ErrConflict", state, err)
			}
			requireSchedule(t, store, state, 2_000)
			requireSkipHistory(t, store, seed.Span)
		})
	}
}

func TestRecordSkipRechecksStateAndCursorAtTransactionBegin(t *testing.T) {
	for _, state := range []contract.State{contract.StatePaused, contract.StateDeleted, contract.StateEnabled} {
		name := string(state)
		if state == contract.StateEnabled {
			name = "cursor advanced"
		}
		t.Run(name, func(t *testing.T) {
			writer, root := initializedStore(t)
			createSchedule(t, writer, testScheduleID)
			seed := historySkip(1_000, 2_000)
			if err := writer.RecordSkip(testContext(t), seed); err != nil {
				t.Fatal(err)
			}
			store, gate := gatedSkipStore(t, root)
			finish := txfixture.SkipBeforeBegin(t, testContext(t), store, gate, historySkip(2_000, 4_000))
			cursor, spans := int64(2_000), []contract.SkipSpan{seed.Span}
			if state == contract.StateEnabled {
				winner := historySkip(2_000, 3_000)
				if err := writer.RecordSkip(testContext(t), winner); err != nil {
					t.Fatal(err)
				}
				cursor, spans = 3_000, []contract.SkipSpan{winner.Span, seed.Span}
			} else {
				change := contract.StateChange{ScheduleID: testScheduleID, From: contract.StateEnabled, To: state}
				if err := writer.ChangeState(testContext(t), change); err != nil {
					t.Fatal(err)
				}
			}
			if err := finish(); !errors.Is(err, contract.ErrConflict) {
				t.Errorf("skip after concurrent %s err=%v, want ErrConflict", name, err)
			}
			requireSchedule(t, writer, state, cursor)
			requireSkipHistory(t, writer, spans...)
		})
	}
}

func historySkip(from, to int64) contract.Skip {
	return contract.Skip{
		ScheduleID: testScheduleID, ExpectedCursor: at(from),
		Span: contract.SkipSpan{From: at(from), To: at(to), Reason: contract.SkipMissedCapacity},
	}
}

func requireSkipHistory(t *testing.T, store *Store, want ...contract.SkipSpan) {
	t.Helper()
	page, err := store.History(testContext(t), contract.HistoryPage{ScheduleID: testScheduleID, Limit: contract.MaxPageLimit})
	if err != nil || page.More || len(page.Entries) != len(want) {
		t.Fatalf("history %+v, %v; want %d skip spans", page, err, len(want))
	}
	for i, span := range want {
		got, isSkip := page.Entries[i].Skip()
		if !isSkip || !got.From.Equal(span.From) || !got.To.Equal(span.To) || got.Reason != span.Reason {
			t.Errorf("history entry %d = %+v, isSkip=%t; want %+v", i, got, isSkip, span)
		}
	}
}

func gatedSkipStore(t *testing.T, root string) (*Store, *txfixture.Gate) {
	t.Helper()
	connector, gate := txfixture.HoldBegin(storeConnector(t, DatabasePath(root)))
	store, err := openWithConnector(testContext(t), connector, DatabasePath(root), testRootID, runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close gated skip store: %v", err)
		}
	})
	return store, gate
}

func TestRecordSkipIsACompareAndSet(t *testing.T) {
	store, _ := initializedStore(t)
	createSchedule(t, store, testScheduleID)
	stale := contract.Skip{
		ScheduleID: testScheduleID, ExpectedCursor: at(900),
		Span: contract.SkipSpan{From: at(1_000), To: at(2_000), Reason: contract.SkipOverlapActive},
	}
	if err := store.RecordSkip(testContext(t), stale); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("stale skip err=%v, want ErrConflict", err)
	}
	requireSchedule(t, store, contract.StateEnabled, 1_000)
	requireHistoryLength(t, store, 0)
	paused := contract.Skip{
		ScheduleID: testScheduleID, ExpectedCursor: at(1_000),
		Span: contract.SkipSpan{From: at(1_000), To: at(2_000), Reason: contract.SkipPaused},
	}
	if err := store.RecordSkip(testContext(t), paused); err == nil {
		t.Fatal("paused skip recorded outside resume")
	}
	missing := contract.Skip{
		ScheduleID: otherSchedule, ExpectedCursor: at(1_000),
		Span: contract.SkipSpan{From: at(1_000), To: at(2_000), Reason: contract.SkipBlockedUncertain},
	}
	if err := store.RecordSkip(testContext(t), missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing schedule skip err=%v, want fs.ErrNotExist", err)
	}
}
