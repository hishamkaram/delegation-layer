package submitter_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/pinned"
	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/submitter"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// The root a watch reads can be replaced by another one at the same path, with
// a task of the same ID. That task was never watched.
func TestAReplacedRootTakesNoMessage(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	watched, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	pin, err := watched.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before := taskfiles.Snapshot(t, store.Root)
	line := input.Line{Number: 7, Message: taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "faster"}}
	answer := submitter.Submitter{Task: pinned.Task{Root: store.Root, Registry: predicate.Default(), Pin: pin, ID: td.TaskID}}.Submit(t.Context(), line)
	if answer.Line != 7 || answer.MessageID != line.Message.ID || answer.Delivery != nil || answer.Error == nil || answer.Error.Code != "task_evidence_invalid" || answer.Error.NextAction != "stop_and_report" {
		t.Fatalf("%+v, %+v", answer, answer.Error)
	}
	if !reflect.DeepEqual(taskfiles.Snapshot(t, store.Root), before) {
		t.Fatal("the replaced root was changed")
	}
}

// A watched task can be pruned before the next message.
func TestAPrunedTaskIsToldAsPruned(t *testing.T) {
	kept, pruned, _ := lifecyclefixture.NewAppTestTask(t, false)
	pin, err := kept.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	retirementtest.CloseLifetime(t, pruned, lifetimerecord.LifetimeTerminationBudget)
	retirementtest.EnableRetention(t, kept)
	retirementtest.RetireClosed(t, kept, pruned.TaskID)
	line := input.Line{Number: 1, Message: taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "faster"}}
	answer := submitter.Submitter{Task: pinned.Task{Root: kept.Root, Registry: predicate.Default(), Pin: pin, ID: pruned.TaskID}}.Submit(t.Context(), line)
	if answer.Error == nil || answer.Error.Code != "task_pruned" || answer.Error.NextAction != "none" {
		t.Fatalf("%+v, %+v", answer, answer.Error)
	}
}
