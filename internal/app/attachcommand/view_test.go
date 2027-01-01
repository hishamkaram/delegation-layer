package attachcommand_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	attachview "github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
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
	left := view.Attach(ctx, arguments, func(opening app.Opening) { submit = opening.Submit }, func(sent record.Record) error {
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

// What a person wrote but did not send stays with the task for the next window,
// also if it is kept after the watch ended.
func TestUnsentTextStaysWithTheTask(t *testing.T) {
	task := admit(t, true)
	task.ready(taskinteraction.InteractionCapabilities{Clarification: true, Steering: true, Version: taskinteraction.CurrentVersion})
	view := app.NewWorkbench(app.Dependencies{})
	arguments := app.Arguments{Values: commandinput.Values{Root: task.store.Root, TaskID: task.td.TaskID}}
	look := func() (folder unsent.Folder, found unsent.Found) {
		t.Helper()
		ctx, leave := context.WithCancel(t.Context())
		defer leave()
		view.Attach(ctx, arguments, func(task app.Opening) {
			var err error
			if found, err = task.Unsent.Recover(ctx); err != nil {
				t.Error(err)
			}
			folder = task.Unsent
		}, func(record.Record) error { leave(); return nil })
		return folder, found
	}
	folder, found := look()
	if found.Slot != nil {
		t.Fatalf("a new task has text: %+v", found)
	}
	slot, err := folder.Claim(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	written := unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Guidance}, Text: "use tabs"}}}
	if err = slot.Keep(t.Context(), written); err != nil {
		t.Fatal(err)
	}
	if _, found = look(); found.Slot != nil {
		t.Fatalf("taken from an open window: %+v", found)
	}
	if err = slot.Release(); err != nil {
		t.Fatal(err)
	}
	if _, found = look(); found.Slot == nil || !found.Written.Equal(written) {
		t.Fatalf("the next window found %+v", found)
	}
	if err = errors.Join(found.Slot.Keep(t.Context(), unsent.Written{}), found.Slot.Release()); err != nil {
		t.Fatal(err)
	}
	if sent := task.messages(); len(sent) != 0 {
		t.Fatalf("the task got %+v", sent)
	}
	task.finish()
}
