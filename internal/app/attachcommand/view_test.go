package attachcommand_test

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	attachview "github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// A person's view gets the same records as a program and answers through the
// same store. An answer sent twice, or sent after the watch, is saved once.
func TestAViewAnswersTheQuestionItShows(t *testing.T) {
	task := admit(t, true)
	task.ready(taskinteraction.InteractionCapabilities{Clarification: true, Steering: true, Version: taskinteraction.CurrentVersion})
	view := app.NewWorkbench(app.Dependencies{})
	arguments := app.Arguments{Values: commandinput.Values{Root: task.store.Root, TaskID: task.td.TaskID}}
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	var submit attachview.Submit
	var answer input.Line
	left := view.Attach(ctx, arguments, func(save attachview.Submit) { submit = save }, func(sent record.Record) error {
		if sent.Question == nil {
			return nil
		}
		message := taskinteraction.InteractionMessage{ID: firstID, Kind: "reply", RequestID: "q1", Answers: map[string][]string{"color": {"b"}}, Author: "tui"}
		answer = input.Line{Message: message, QuestionSequence: sent.Question.Sequence}
		if saved := submit(ctx, answer); saved.Error != nil || saved.Delivery == nil {
			t.Errorf("the answer was not saved: %+v", saved)
		}
		leave()
		return nil
	})
	if left.Exit != 1 || left.Failure == nil {
		t.Fatalf("a watch that was left: %+v", left)
	}
	if again := submit(t.Context(), answer); again.Error != nil || again.Delivery == nil {
		t.Fatalf("the same answer again: %+v", again)
	}
	if saved := task.messages(); len(saved) != 1 || saved[0].ID != firstID {
		t.Fatalf("saved messages: %+v", saved)
	}
	task.finish()
	if ended := view.Attach(t.Context(), arguments, nil, func(record.Record) error { return nil }); ended.Exit == 1 || ended.Failure != nil {
		t.Fatalf("the ended task: %+v", ended)
	}
	arguments.TaskID = secondID
	if missing := view.Attach(t.Context(), arguments, nil, func(record.Record) error { return nil }); missing.Exit != 1 || missing.Failure == nil || missing.Failure.Code != "task_not_found" {
		t.Fatalf("an unknown task: %+v", missing)
	}
}
