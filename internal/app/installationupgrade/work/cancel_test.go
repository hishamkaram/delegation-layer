package work

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/cancelqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Replace the state of the single test-owned status row without touching
// its admission identity. The fixture transport logs all queue commands.
func changeState(t *testing.T, fixture cancelqueue.Fixture, state string) {
	t.Helper()
	var path string
	for _, entry := range fixture.Options().Environment {
		if value, ok := strings.CutPrefix(entry, "FAKE_STATUS_PATH="); ok {
			path = value
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Tasks  map[string]map[string]json.RawMessage `json:"tasks"`
		Groups json.RawMessage                       `json:"groups"`
	}
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Tasks) != 1 || saved.Tasks["7"] == nil {
		t.Fatal("fixture task missing")
	}
	saved.Tasks["7"]["status"] = json.RawMessage(state)
	data, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixtureTask(t *testing.T, fixture cancelqueue.Fixture, id string) *taskdir.TaskDir {
	t.Helper()
	store, err := taskdir.OpenStore(fixture.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	td, err := store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	return td
}

func TestCancellationRecoversOnlyTheExactStashedReceipt(t *testing.T) {
	f := cancelqueue.New(t)
	id := f.CreateTask(t)
	f.PublishReady(t)
	runtime := prepare(t, f)
	td := fixtureTask(t, f, id)
	original, err := td.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the interruption between a successful stashed add and
	// publication of its numeric address in this isolated fixture.
	if err = os.Remove(filepath.Join(td.Dir, "supervisor.ref.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Inspect(t.Context(), f.Root()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unreceipted queued work admitted: %v", err)
	}
	changeState(t, f, `{"Stashed":{"enqueue_at":null}}`)
	inv, err := runtime.Inspect(t.Context(), f.Root())
	if err != nil || !inv.Same(Inventory{Queued: []string{id}}) {
		t.Fatalf("stashed inventory: %+v %v", inv, err)
	}
	if _, err = td.ReadSupervisorReceipt(); !task.RecordAbsent(err) {
		t.Fatalf("passive probe modified receipt: %v", err)
	}
	if err = runtime.Cancel(t.Context(), f.Root(), id); err != nil {
		t.Fatal(err)
	}
	receipt, err := td.ReadDurableSupervisorReceipt()
	if err != nil || *receipt != *original {
		t.Fatalf("address not recovered: %v", err)
	}
	log, err := os.ReadFile(f.CommandLog())
	if err != nil || strings.Count(string(log), "remove\n") != 1 || strings.Contains(string(log), "enqueue\n") {
		t.Fatalf("stashed cancellation: commands=%s err=%v", log, err)
	}
}

func TestCancellationRoutesRunningTaskToLifetimeOwner(t *testing.T) {
	root, f, id, td := cancelqueue.WithLifetimeOwner(t)
	f.PublishReady(t)
	runtime := prepare(t, f)
	changeState(t, f, `{"Running":{"enqueued_at":"2026-09-13T20:00:00.123456789Z","start":"2026-09-13T20:00:00.123456789Z"}}`)
	inv, err := runtime.Inspect(t.Context(), root)
	if err != nil || !inv.Same(Inventory{Running: []string{id}}) {
		t.Fatalf("running inventory: %+v %v", inv, err)
	}
	if err = runtime.Cancel(t.Context(), root, id); err != nil {
		t.Fatal(err)
	}
	stops, err := td.ReadStopRecords()
	if err != nil || len(stops) != 1 {
		t.Fatalf("running stop not persisted: %d %v", len(stops), err)
	}
	assertNoQueueMutation(t, f)
}

func TestCancellationPreservesLateTerminalWinner(t *testing.T) {
	f := cancelqueue.New(t)
	id := f.CreateTask(t)
	f.PublishReady(t)
	runtime := prepare(t, f)
	inv, err := runtime.Inspect(t.Context(), f.Root())
	if err != nil || len(inv.Queued) != 1 {
		t.Fatalf("missing active row: %+v %v", inv, err)
	}
	td := fixtureTask(t, f, id)
	outcome := fixtureturn.Require(t, td, predicateref.FixturePredicateRef(), "answer\n", func() error { return nil })
	if err = runtime.Cancel(t.Context(), f.Root(), id); err != nil {
		t.Fatal(err)
	}
	stops, err := td.ReadStopRecords()
	if err != nil || len(stops) != 0 {
		t.Fatalf("late completion received stop: %d %v", len(stops), err)
	}
	inspection, err := td.InspectDurableContext(t.Context())
	if err != nil || !inspection.Terminal() || inspection.Outcome.Verdict != outcome.Verdict {
		t.Fatalf("winner lost: %v", err)
	}
	assertNoQueueMutation(t, f)
}

func assertNoQueueMutation(t *testing.T, f cancelqueue.Fixture) {
	t.Helper()
	log, err := os.ReadFile(f.CommandLog())
	if err != nil || strings.Contains(string(log), "remove\n") || strings.Contains(string(log), "kill\n") {
		t.Fatalf("unexpected queue mutation: commands=%s err=%v", log, err)
	}
}
