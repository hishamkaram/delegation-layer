package attach_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/displayfixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

// Each step waits for the record that the step before it caused, so the order
// below is the order a person sees while the task runs.
func TestALiveTaskIsFollowedStepByStep(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	var steps []string
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(sent record.Record) error {
		switch {
		case sent.Type == record.TypeState && sent.State.Activity.Name == activity.Working && len(steps) == 0:
			steps = append(steps, "working "+strings.Join(sent.State.Accepts, "+"))
			live.write(`{"say":["hel`)
			live.write(`lo"]}` + "\n" + `{"say":["held back`)
		case sent.Type == record.TypeOutput && sent.Output.Text.Text == "hello":
			steps = append(steps, "hello")
			live.ask("color", "Which?")
		case sent.Type == record.TypeState && sent.State.Activity.Name == activity.WaitingForYou:
			steps = append(steps, "waiting for "+sent.State.Questions[0].ID)
		case sent.Type == record.TypeQuestion:
			steps = append(steps, "asked "+sent.Question.Questions[0].Text)
			live.record(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "color", TurnID: "turn"})
			live.write(`"]}` + "\n")
		case sent.Type == record.TypeOutput:
			steps = append(steps, sent.Output.Text.Text)
			live.finish(0)
		}
		return nil
	})
	want := []string{"working watch+reply+steer", "hello", "waiting for color", "asked Which?", "held back"}
	if got.err != nil || !slices.Equal(steps, want) {
		t.Fatalf("steps %q, %v", steps, got.err)
	}
	if state := got.of(record.TypeState); len(state[len(state)-1].State.Questions) != 0 || state[len(state)-1].State.Activity.Name != activity.Ended {
		t.Fatalf("last state %+v", state[len(state)-1].State)
	}
}

// The watcher reads files that the runner appends to; there is nothing the
// runner could wait for.
func TestASlowReaderDelaysNobodyAndLosesNothing(t *testing.T) {
	t.Parallel()
	const lines = 3000
	live := launch(t, false)
	blocked, resume := make(chan struct{}), make(chan struct{})
	finished := make(chan watched, 1)
	go func() {
		first := true
		finished <- live.watch(t.Context(), commonCatalog(t), attach.Options{All: true}, func(record.Record) error {
			if first {
				first = false
				close(blocked)
				<-resume
			}
			return nil
		})
	}()
	<-blocked
	want := make([]string, lines)
	for index := range want {
		want[index] = fmt.Sprintf("line %d", index)
		live.write(`{"say":["` + want[index] + `"]}` + "\n")
	}
	live.finish(0)
	close(resume)
	got := <-finished
	if got.err != nil || !slices.Equal(got.texts(), want) || got.last().End == nil {
		t.Fatalf("%d of %d lines, %v", len(got.texts()), lines, got.err)
	}
}

// A result can be collected while a watcher of the same task is stuck.
func TestAStuckReaderDoesNotHoldBackACollector(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write(`{"say":["answer"]}` + "\n")
	live.seal(0)
	live.release()
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{All: true}, func(sent record.Record) error {
		if sent.Type == record.TypeOutput {
			live.collect()
		}
		return nil
	})
	if got.err != nil || got.last().End == nil || got.last().End.Verdict != task.VerdictCommitted {
		t.Fatalf("%v, %+v", got.err, got.last())
	}
}

// Nothing exists for a task that waits in the queue. Its output and questions
// are found when they appear, and each stream moves on its own.
func TestATaskIsFollowedFromBeforeItsLaunch(t *testing.T) {
	t.Parallel()
	live := admit(t, true)
	var steps []string
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{Native: true}, func(sent record.Record) error {
		switch {
		case sent.State != nil && len(steps) == 0:
			steps = append(steps, "not started")
			live.start()
			live.writeError("starting\n")
			live.write(`{"say":["half`)
		case sent.Native != nil && sent.Native.Stream == "stderr":
			steps = append(steps, "stderr "+string(sent.Native.Data))
			live.write(` a line"]}` + "\n")
			live.finish(0)
		case sent.Output != nil:
			steps = append(steps, "stdout "+sent.Output.Text.Text)
		}
		return nil
	})
	want := []string{"not started", "stderr starting\n", "stdout half a line"}
	if got.err != nil || !slices.Equal(steps, want) || got.last().End == nil {
		t.Fatalf("%q, %v", steps, got.err)
	}
}

func TestOutputThatIsNotWhatWasPromisedIsNamedInPlace(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write(`{"say":["one"]}` + "\n\n" + `{"say":` + "\n" + `{"say":["two"]}` + "\n")
	live.finish(0)
	got := live.watchAll(attach.Options{})
	outputs := got.of(record.TypeOutput)
	if len(outputs) != 3 || outputs[1].Output.Kind != display.KindUnreadable {
		t.Fatalf("outputs %+v", outputs)
	}
	bad := outputs[1].Output.Unreadable
	if bad.Offset != 17 || bad.Length != 7 || bad.Reason == "" || got.exit != 0 || !slices.Equal(got.texts(), []string{"one", "two"}) {
		t.Fatalf("unreadable %+v, texts %v, exit %d", bad, got.texts(), got.exit)
	}
}

func TestAProviderWithoutTheCommonFormIsStillWatched(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write("plain text\n")
	live.finish(0)
	got := live.watch(t.Context(), displayfixture.Catalog(t, nil), attach.Options{}, nil)
	first := got.records[0].State
	if got.err != nil || first.Output != record.NativeOnly || !strings.Contains(first.OutputHint, "--native") || len(got.of(record.TypeOutput)) != 0 {
		t.Fatalf("%+v, %v", first, got.err)
	}
	native := live.watch(t.Context(), displayfixture.Catalog(t, nil), attach.Options{Native: true}, nil)
	lines := native.of(record.TypeNative)
	if native.err != nil || len(lines) != 1 || string(lines[0].Native.Data) != "plain text\n" || !lines[0].Native.LineEnd || native.records[0].State.OutputHint != "" {
		t.Fatalf("%+v, %v", lines, native.err)
	}
}

func TestOutputFilesThatChangedAreReported(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(path string) error
		want   error
	}{
		"replaced": {func(path string) error {
			return errors.Join(os.Rename(path, path+".old"), os.WriteFile(path, []byte(strings.Repeat("x", 100)), 0o600))
		}, logrange.ErrObjectReplaced},
		"shortened": {func(path string) error { return os.Truncate(path, 1) }, logrange.ErrTruncated},
		"removed":   {func(path string) error { return os.Rename(path, path+".old") }, logrange.ErrObjectReplaced},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			live := launch(t, false)
			live.write(`{"say":["one"]}` + "\n")
			path := filepath.Join(live.td.Dir, "raw", "stdout")
			during := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(sent record.Record) error {
				if sent.Type == record.TypeOutput {
					return test.change(path)
				}
				return nil
			})
			if !errors.Is(during.err, test.want) || during.after == "" {
				t.Fatalf("while watching: %v", during.err)
			}
			between := live.watch(t.Context(), commonCatalog(t), attach.Options{After: during.after}, nil)
			if !errors.Is(between.err, test.want) {
				t.Fatalf("after reconnecting: %v", between.err)
			}
		})
	}
}

func TestAJournalThatLostRecordsIsReported(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	live.ask("one", "?")
	live.write(`{"say":["next"]}` + "\n")
	first := live.watch(t.Context(), commonCatalog(t), attach.Options{}, leaveAfterQuestion())
	if len(first.of(record.TypeQuestion)) != 1 {
		t.Fatalf("records %+v, %v", first.records, first.err)
	}
	live.removeRecord("interaction/00000000000000000002.json")
	second := live.watch(t.Context(), commonCatalog(t), attach.Options{After: first.last().Cursor}, nil)
	if !errors.Is(second.err, task.ErrEvidenceFault) {
		t.Fatalf("a journal shorter than the cursor was accepted: %v", second.err)
	}
}

// leaveAfterQuestion accepts records up to the first question.
func leaveAfterQuestion() attach.Emit {
	asked := false
	return func(sent record.Record) error {
		if asked {
			return errReaderLeft
		}
		asked = sent.Type == record.TypeQuestion
		return nil
	}
}

func TestAWatchStopsWhenItsCallerDoes(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got := live.watch(ctx, commonCatalog(t), attach.Options{}, func(record.Record) error { cancel(); return nil })
	if !errors.Is(got.err, context.Canceled) || got.after == "" {
		t.Fatalf("stopped with %v, cursor %q", got.err, got.after)
	}
}

func TestAMissingTaskIsAnError(t *testing.T) {
	t.Parallel()
	live := admit(t, false)
	live.id = strings.Repeat("0", 32)
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil)
	if !task.RecordAbsent(got.err) || len(got.records) != 0 || got.after != "" {
		t.Fatalf("%v, %+v", got.err, got.records)
	}
}

// What the receiver met says nothing about the task's records.
func TestAFileThatTheReceiverMissesIsNotARecordOfTheTask(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(record.Record) error { return os.ErrNotExist })
	var refused *attach.EmitError
	if !errors.As(got.err, &refused) || !errors.Is(got.err, os.ErrNotExist) || errors.Is(got.err, task.ErrEvidenceFault) {
		t.Fatalf("%v", got.err)
	}
}

func TestATaskThatIsPrunedWhileItIsWatchedIsReported(t *testing.T) {
	t.Parallel()
	for _, moment := range []record.Type{record.TypeState, record.TypeOutput} {
		t.Run(string(moment), func(t *testing.T) {
			t.Parallel()
			live := admit(t, false)
			lifetimefixture.RecordRecoverableLifetime(t, live.td, "boot")
			live.start()
			live.write(`{"say":["so far"]}` + "\n")
			live.release()
			live.closeLifetime(lifetimerecord.LifetimeTerminationRequested)
			retirementtest.EnableRetention(t, live.store)
			got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(sent record.Record) error {
				if sent.Type == moment {
					retirementtest.RetireClosed(t, live.store, live.id)
				}
				return nil
			})
			if !taskretirement.PrunedOnly(got.err) || got.exit != 1 || len(got.of(record.TypeEnd)) != 0 {
				t.Fatalf("exit %d, %v, %+v", got.exit, got.err, got.records)
			}
		})
	}
}

// A cursor from a watch that could not choose its starting places would make
// the next watch skip output without saying so.
func TestAWatchThatCouldNotStartGivesNoCursor(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write(`{"say":["one"]}` + "\n")
	path := filepath.Join(live.td.Dir, "raw", "stderr")
	live.must(errors.Join(os.Rename(path, path+".old"), os.Mkdir(path, 0o700)))
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{Native: true}, nil)
	if got.err == nil || got.exit != 1 || got.after != "" || len(got.records) != 0 {
		t.Fatalf("exit %d, cursor %q, %v", got.exit, got.after, got.err)
	}
}

// A task that lost a record it is defined by is damaged, not missing.
func TestATaskWithoutItsBriefIsDamagedNotMissing(t *testing.T) {
	t.Parallel()
	live := admit(t, false)
	live.removeRecord("brief.md")
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil)
	if !errors.Is(got.err, task.ErrEvidenceFault) || task.RecordAbsent(got.err) {
		t.Fatalf("%v", got.err)
	}
}

// Display output is only shown. However a converter fails, the task's files
// and its result stay as they were.
func TestDamagedDisplayOutputNeverChangesTheTask(t *testing.T) {
	broken := errors.New("converter failed")
	for name, convert := range map[string]func(providerjson.Value, display.Emit) error{
		"unreadable": func(providerjson.Value, display.Emit) error { return &fieldfault.FieldError{Code: "damaged"} },
		"failing":    func(providerjson.Value, display.Emit) error { return broken },
	} {
		live := launch(t, false)
		catalog := displayfixture.Catalog(t, func(taskspec.TaskRecord) display.Converter {
			return display.Converter{Revision: "broken-1", Convert: convert}
		})
		live.write("{\"say\":[\"the answer\"]}\n")
		live.finish(0)
		before := taskFiles(t, live.td.Dir)
		got := live.watch(t.Context(), catalog, attach.Options{All: true}, nil)
		if name == "failing" {
			if !errors.Is(got.err, broken) || len(got.of(record.TypeEnd)) != 0 {
				t.Errorf("%s: %v", name, got.err)
			}
		} else if got.err != nil || got.of(record.TypeEnd)[0].End.Verdict != "committed" {
			t.Errorf("%s: %v", name, got.err)
		}
		if after := taskFiles(t, live.td.Dir); !maps.Equal(before, after) {
			t.Errorf("%s: watching changed the task's files", name)
		}
		if whole := live.watchAll(attach.Options{All: true}); string(whole.of(record.TypeResult)[0].Result.Data) != "{\"say\":[\"the answer\"]}\n" {
			t.Errorf("%s: result changed", name)
		}
	}
}

func taskFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil || len(files) == 0 {
		t.Fatalf("%d files: %v", len(files), err)
	}
	return files
}

// A person who cannot write to a task has to learn why.
func TestTheStateSaysWhyNothingCanBeSent(t *testing.T) {
	t.Parallel()
	able := func(clarification, steering bool) func(*testing.T) *liveTask {
		return func(t *testing.T) *liveTask {
			live := admit(t, true)
			live.able = taskinteraction.InteractionCapabilities{Clarification: clarification, Steering: steering}
			live.start()
			return live
		}
	}
	queued := func(t *testing.T) *liveTask {
		live := admit(t, true)
		live.queue()
		return live
	}
	starting := func(t *testing.T) *liveTask {
		live := admit(t, true)
		permit, err := live.td.PrepareStart(0)
		live.must(err)
		t.Cleanup(func() { live.must(permit.Release()) })
		live.must(errors.Join(permit.Consume(), live.td.RecordStarted(0), live.td.BeginInteraction()))
		return live
	}
	ended := func(t *testing.T) *liveTask {
		live := launch(t, true)
		live.finish(0)
		return live
	}
	for name, test := range map[string]struct {
		task         func(*testing.T) *liveTask
		accepts      string
		reply, steer taskinteraction.UnavailableReason
	}{
		"takes both":      {task: able(true, true), accepts: "watch+reply+steer"},
		"takes answers":   {task: able(true, false), accepts: "watch+reply", steer: taskinteraction.SteeringUnsupported},
		"takes guidance":  {task: able(false, true), accepts: "watch+steer", reply: taskinteraction.ClarificationUnsupported},
		"not interactive": {task: func(t *testing.T) *liveTask { return launch(t, false) }, accepts: "watch", reply: taskinteraction.NotInteractive, steer: taskinteraction.NotInteractive},
		"queued":          {task: queued, accepts: "watch", reply: taskinteraction.NotStarted, steer: taskinteraction.NotStarted},
		"starting":        {task: starting, accepts: "watch", reply: taskinteraction.NotReady, steer: taskinteraction.NotReady},
		"ended":           {task: ended, accepts: "watch"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			state := test.task(t).watch(ctx, commonCatalog(t), attach.Options{}, func(record.Record) error { leave(); return nil }).records[0].State
			if strings.Join(state.Accepts, "+") != test.accepts || state.Unavailable["reply"] != test.reply || state.Unavailable["steer"] != test.steer {
				t.Fatalf("%s: accepts %v, unavailable %v", state.Activity.Name, state.Accepts, state.Unavailable)
			}
		})
	}
}

// A provider may ask the same thing again under the same ID. Only the sequence
// tells the two apart, and an answer has to name the open one.
func TestTheStateTellsTheSameQuestionAskedTwiceApart(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	live.ask("color", "Which?")
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	open := []uint64{}
	live.watch(ctx, commonCatalog(t), attach.Options{}, func(sent record.Record) error {
		switch {
		case sent.State != nil && len(sent.State.Questions) == 1:
			open = append(open, sent.State.Questions[0].Sequence)
		case sent.Question != nil && sent.Question.Sequence == 2:
			live.record(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "color"})
			live.ask("color", "Which?")
		case sent.Question != nil:
			leave()
		}
		return nil
	})
	if !slices.Equal(open, []uint64{2, 4}) {
		t.Fatalf("the open question was named as %v", open)
	}
}
