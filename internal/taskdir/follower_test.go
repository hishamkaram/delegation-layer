package taskdir_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionjournal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func openReader(t *testing.T, store *taskdir.Store) *taskdir.ReadOnlyStore {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	return reader
}

func askFollowed(t *testing.T, td *taskdir.TaskDir, id string) {
	t.Helper()
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: id, TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: "?", FreeText: true}}}}))
}

// A follower must always say what reading the whole journal again says.
func TestAFollowerAgreesWithAFreshReadAfterEveryRecord(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	reader := openReader(t, store)
	follower := reader.FollowInteraction(td.TaskID)
	var followed []taskinteraction.InteractionEvent
	var earlier *taskinteraction.InteractionState
	steps := []func(){
		func() {},
		func() { askFollowed(t, td, "one"); askFollowed(t, td, "two") },
		func() {
			_, err := td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn-1", Text: "go"})
			testassert.Must(t, err)
		},
		func() {
			testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "one", TurnID: "turn-1"}))
		},
		func() { testassert.Must(t, td.SealInteraction()) },
	}
	for index, step := range steps {
		step()
		events, err := follower.Read(t.Context())
		testassert.Must(t, err)
		followed = append(followed, events...)
		all, _, err := td.InteractionEvents(0)
		testassert.Must(t, err)
		if !reflect.DeepEqual(followed, all) || follower.Sequence() != uint64(len(all)) {
			t.Fatalf("step %d: followed %d of %d events", index, len(followed), len(all))
		}
		state, err := follower.State(t.Context())
		testassert.Must(t, err)
		fresh, err := reader.ReadTaskInteractionState(t.Context(), td.TaskID)
		testassert.Must(t, err)
		if !reflect.DeepEqual(state, fresh) {
			t.Fatalf("step %d: followed state %+v, fresh state %+v", index, state, fresh)
		}
		if index == 1 {
			earlier = state
		}
	}
	if !follower.Closed() {
		t.Fatal("the closing record was not seen")
	}
	if len(earlier.PendingRequests) != 2 || earlier.PendingRequests[0].ID != "one" {
		t.Fatalf("a later record changed an earlier state: %+v", earlier.PendingRequests)
	}
}

func TestAFollowerReturnsWhatCameBeforeADamagedRecord(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	askFollowed(t, td, "one")
	askFollowed(t, td, "two")
	all, _, err := td.InteractionEvents(0)
	testassert.Must(t, err)
	last := filepath.Join(td.Dir, "interaction", interactionjournal.Name(uint64(len(all))))
	testassert.Must(t, errors.Join(os.Remove(last), os.WriteFile(last, []byte("{"), 0o600)))
	follower := openReader(t, store).FollowInteraction(td.TaskID)
	events, err := follower.Read(t.Context())
	if err == nil || len(events) != len(all)-1 {
		t.Fatalf("%d of %d events, %v", len(events), len(all), err)
	}
	if events, err = follower.Read(t.Context()); err == nil || len(events) != 0 {
		t.Fatalf("the follower passed a damaged record: %d events, %v", len(events), err)
	}
}

func TestACapturedFileIsAbsentUntilItsTaskStarts(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	request, meta, brief := taskfixture.Input(t, store.RootID)
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	reader := openReader(t, store)
	file, err := reader.OpenCapturedFile(t.Context(), td.TaskID, "stdout")
	if file != nil || err != nil {
		t.Fatalf("before the start: %v %v", file, err)
	}
	if _, err = reader.OpenCapturedFile(t.Context(), strings.Repeat("0", 32), "stdout"); !task.RecordAbsent(err) {
		t.Fatalf("missing task: %v", err)
	}
	if _, err = reader.OpenCapturedFile(t.Context(), td.TaskID, "other"); err == nil {
		t.Fatal("an unknown stream was opened")
	}
}
