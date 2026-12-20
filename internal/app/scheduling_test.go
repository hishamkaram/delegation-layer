package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulermigration"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	legacyfixture "github.com/hishamkaram/delegation-layer/internal/app/schedulelegacy/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestScheduleLegacyV1HistoryAndEvidenceArePassive(t *testing.T) {
	root := legacyfixture.Materialize(t, ".")
	beforeMigration := schedulefixture.Snapshot(t, root)
	refused, code, _ := schedulefixture.Run(t, Run, root, "history", strings.Repeat("a", 32))
	if code != 1 || refused.ScheduleQueryError == nil || refused.ScheduleQueryError.Code != "migration_required" {
		t.Fatalf("legacy read did not require explicit migration: %+v code=%d", refused, code)
	}
	if !reflect.DeepEqual(beforeMigration, schedulefixture.Snapshot(t, root)) {
		t.Fatal("passive legacy refusal mutated storage")
	}
	migrateLegacySchedule(t, root)
	before := schedulefixture.Snapshot(t, root)
	history, code, _ := schedulefixture.Run(t, Run, root, "history", strings.Repeat("a", 32))
	if code != 0 || history.ScheduleHistory == nil || len(history.ScheduleHistory.Entries) != 2 {
		t.Fatalf("pre-change history unreadable: code=%d response=%+v", code, history)
	}
	for index, fixture := range []struct {
		id          string
		publication task.Publication
	}{
		{strings.Repeat("d", 32), task.PublicationCommitted},
		{strings.Repeat("c", 32), task.PublicationPending},
	} {
		assertLegacyReleasedOccurrence(t, history.ScheduleHistory.Entries[index].Occurrence, fixture.id)
		assertLegacyExecutionEvidence(t, root, fixture.id, fixture.publication.String())
	}
	if !reflect.DeepEqual(before, schedulefixture.Snapshot(t, root)) {
		t.Fatal("passive queries modified pre-change persisted bytes")
	}
}

func assertLegacyReleasedOccurrence(t *testing.T, row *scheduleview.OccurrenceResponse, id string) {
	t.Helper()
	if row == nil || row.TaskID != id || row.Reservation != "released" || row.Release == nil {
		t.Fatalf("pre-change occurrence changed: %+v", row)
	}
}

func assertLegacyExecutionEvidence(t *testing.T, root, id, publication string) {
	t.Helper()
	execution, code, _ := schedulefixture.Run(t, Run, root, "execution", id)
	if code != 0 || execution.ScheduleExecution == nil || !execution.ScheduleExecution.Complete {
		t.Fatalf("pre-change evidence unreadable: code=%d response=%+v", code, execution)
	}
	facts := execution.ScheduleExecution.LocalEvidence
	if facts == nil || facts.Publication != publication || !facts.Closure.Closed || len(facts.Raw) != 2 {
		t.Fatalf("pre-change facts changed: %+v", facts)
	}
}

func TestScheduleLegacyV1CollectRepairsSameReleasedOccurrence(t *testing.T) {
	root := legacyfixture.Materialize(t, ".")
	migrateLegacySchedule(t, root)
	id := strings.Repeat("c", 32)
	before, code, _ := schedulefixture.Run(t, Run, root, "execution", id)
	if code != 0 || before.ScheduleExecution.LocalEvidence.Publication != task.PublicationPending.String() {
		t.Fatalf("pre-change pending fixture invalid: %+v", before)
	}
	startPath := filepath.Join(root, "tasks", id, "provider.start")
	start, err := os.ReadFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	result := collect(Arguments{Values: commandinput.Values{Root: root, TaskID: id}}, storeDependencies{})
	if result.err != nil || result.code != 0 || result.response.Publication != task.PublicationCommitted.String() {
		t.Fatalf("old sealed task could not publish: %+v", result)
	}
	after, code, _ := schedulefixture.Run(t, Run, root, "execution", id)
	if code != 0 || after.ScheduleExecution.LocalEvidence.Publication != task.PublicationCommitted.String() || !reflect.DeepEqual(before.ScheduleExecution.Occurrence, after.ScheduleExecution.Occurrence) {
		t.Fatalf("recovery changed old reservation/cache: before=%+v after=%+v", before, after)
	}
	payload, err := os.ReadFile(filepath.Join(root, "tasks", id, "result.txt"))
	if err != nil || string(payload) != "answer\n" {
		t.Fatalf("old fixture answer changed: %q %v", payload, err)
	}
	currentStart, err := os.ReadFile(startPath)
	if err != nil || string(start) != string(currentStart) {
		t.Fatalf("collection changed the original start: %v", err)
	}
}

func migrateLegacySchedule(t *testing.T, root string) {
	t.Helper()
	result := commandOutcome(schedulermigration.Run(context.Background(), root, Dependencies{}.normalized().storeDependencies().openContext))
	if result.err != nil || result.code != 0 || result.response.Scheduler == nil || result.response.Scheduler.State != "migrated" {
		t.Fatalf("explicit migration failed: %+v", result)
	}
}
