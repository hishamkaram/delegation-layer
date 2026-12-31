package attach_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
	"golang.org/x/sys/unix"
)

func (w watched) last() record.Record { return w.records[len(w.records)-1] }

func TestACommittedTaskEndsWithItsWholeResult(t *testing.T) {
	t.Parallel()
	stdout := `{"say":["` + strings.Repeat("r", 100_000) + `"]}` + "\n"
	live := launch(t, false)
	live.write(stdout)
	live.finish(0)
	got := live.watchAll(attach.Options{})

	var result strings.Builder
	for _, sent := range got.of(record.TypeResult) {
		result.Write(sent.Result.Data)
	}
	end := got.last().End
	if got.exit != 0 || end == nil || end.Verdict != task.VerdictCommitted || result.String() != stdout {
		t.Fatalf("exit %d, end %+v, %d result bytes", got.exit, end, result.Len())
	}
	if end.ResultBytes != int64(len(stdout)) || len(end.ResultSHA256) != 64 || end.Continuation == nil {
		t.Fatalf("end %+v", end)
	}
}

func TestARejectedTaskEndsWithoutAResult(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write(`{"say":["partial"]}` + "\n")
	live.finish(1)
	got := live.watchAll(attach.Options{})
	end := got.last().End
	if got.exit != attach.ExitRejected || end == nil || end.Verdict != task.VerdictRejected || end.ResultBytes != 0 || len(got.of(record.TypeResult)) != 0 {
		t.Fatalf("exit %d, end %+v", got.exit, end)
	}
	if texts := got.texts(); len(texts) != 1 || texts[0] != "partial" {
		t.Fatalf("output %v", texts)
	}
}

// closeLifetime records why the provider is proven gone, as its guardian does.
func (l *liveTask) closeLifetime(cause string) {
	l.t.Helper()
	t, ok := l.t.(*testing.T)
	if !ok {
		l.t.Fatal("a lifetime needs a *testing.T")
	}
	lifetimefixture.CloseRunnerLifetimeAs(t, l.td, cause)
}

func TestATaskThatWasStoppedEndsWithItsReason(t *testing.T) {
	t.Parallel()
	for cause, reason := range map[string]activity.Reason{
		lifetimerecord.LifetimeTerminationRequested: activity.Cancelled,
		lifetimerecord.LifetimeTerminationBudget:    activity.TimedOut,
	} {
		t.Run(string(reason), func(t *testing.T) {
			live := admit(t, false)
			lifetimefixture.RecordRecoverableLifetime(t, live.td, "boot")
			live.start()
			live.write(`{"say":["so far"]}` + "\n" + `{"say":["unfinished line"]}`)
			live.release()
			live.closeLifetime(cause)
			got := live.watchAll(attach.Options{})
			end := got.last().End
			if got.exit != 0 || end == nil || end.Activity.Reason != reason || end.Verdict != "" {
				t.Fatalf("exit %d, end %+v", got.exit, end)
			}
			if texts := got.texts(); len(texts) != 2 {
				t.Fatalf("the last line without a newline was lost: %v", texts)
			}
		})
	}
}

// A stop or the deadline can come after the runner took the task and before it
// launched the provider. Such a task never gets a launch record.
func TestATaskThatWasStoppedBeforeItsLaunchEnds(t *testing.T) {
	t.Parallel()
	live := admit(t, true)
	lifetimefixture.RecordRecoverableLifetime(t, live.td, "boot")
	live.closeLifetime(lifetimerecord.LifetimeTerminationBudget)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	got := live.watch(ctx, commonCatalog(t), attach.Options{Native: true}, nil)
	if got.err != nil || got.exit != 0 || got.last().End == nil || got.last().End.Verdict != "" {
		t.Fatalf("exit %d, %v, %+v", got.exit, got.err, got.last())
	}
}

// Nothing sealed these tasks, so only the watch itself can notice the loss.
func TestAnInterruptedTaskEndsOnlyWithAllItsRecords(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		lost  string
		whole bool
	}{
		"complete":        {"", true},
		"output":          {"raw/stdout", false},
		"question before": {"interaction/00000000000000000002.json", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			live := admit(t, true)
			lifetimefixture.RecordRecoverableLifetime(t, live.td, "boot")
			live.start()
			live.ask("one", "?")
			live.ask("two", "?")
			live.write(`{"say":["so far"]}` + "\n")
			live.release()
			live.closeLifetime(lifetimerecord.LifetimeTerminationRequested)
			if test.lost != "" {
				live.removeRecord(test.lost)
			}
			// As long as a record's name, and sorted after every one.
			live.must(os.WriteFile(filepath.Join(live.td.Dir, "interaction", "journal-record-backup.tmp"), nil, 0o600))
			got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil)
			ended := len(got.of(record.TypeEnd)) == 1
			if ended != test.whole || errors.Is(got.err, task.ErrEvidenceFault) == test.whole {
				t.Fatalf("ended %v, %v", ended, got.err)
			}
		})
	}
}

// A message that was accepted just before the runner died can be saved after
// the task is proven closed. It belongs before the end.
func TestTheEndWaitsForAMessageThatIsBeingSaved(t *testing.T) {
	t.Parallel()
	live := admit(t, true)
	lifetimefixture.RecordRecoverableLifetime(t, live.td, "boot")
	live.start()
	done := make(chan watched, 1)
	var got watched
	steer := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn", Text: "faster"}
	_, err := live.td.SubmitInteractionContext(t.Context(), steer, func(taskinteraction.InteractionMessage, taskinteraction.InteractionState) error {
		live.release()
		live.closeLifetime(lifetimerecord.LifetimeTerminationRequested)
		go func() { done <- live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil) }()
		select {
		case got = <-done:
			t.Error("the watch ended while a message was being saved")
		case <-time.After(2 * time.Second):
		}
		return nil
	})
	live.must(err)
	if t.Failed() {
		return
	}
	if got = <-done; got.err != nil || len(got.of(record.TypeMessage)) != 1 || len(got.last().End.Undelivered) != 1 {
		t.Fatalf("%v, %+v", got.err, got.records)
	}
}

// Collecting holds the same lock as a runner does. That must not make an ended
// task look alive, or it would take a message that nobody will ever deliver.
func TestNoMessageIsAcceptedAfterTheEnd(t *testing.T) {
	t.Parallel()
	live := admit(t, true)
	lifetimefixture.RecordRecoverableLifetime(t, live.td, "boot")
	live.start()
	live.release()
	live.closeLifetime(lifetimerecord.LifetimeTerminationRequested)
	if got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil); got.err != nil || got.last().End == nil {
		t.Fatalf("%v, %+v", got.err, got.records)
	}
	lock, err := os.OpenFile(filepath.Join(live.td.Dir, ".run.lock"), os.O_RDWR, 0)
	live.must(err)
	defer func() { live.must(lock.Close()) }()
	live.must(unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	delivery, err := live.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn", Text: "faster"})
	if !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("%+v, %v", delivery, err)
	}
}

// A runner saves the seal, the closure and the result one after another. Only
// after it lets go of the task can a missing result be called missing.
func TestASealedTaskIsUncollectedOnlyAfterItsRunnerLetGo(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write("answer\n")
	live.seal(0)
	catalog := commonCatalog(t)

	states := 0
	published := live.watch(t.Context(), catalog, attach.Options{}, func(sent record.Record) error {
		if sent.Type == record.TypeState {
			if states++; states == 1 {
				if sent.State.Activity.Name != activity.Finishing {
					t.Errorf("first state %+v", sent.State.Activity)
				}
				live.publish()
				live.release()
			}
		}
		return nil
	})
	if published.err != nil || published.exit != 0 || published.last().End == nil {
		t.Fatalf("exit %d, %v", published.exit, published.err)
	}

	left := launch(t, false)
	left.write("answer\n")
	left.seal(0)
	left.release()
	stopped := left.watch(t.Context(), catalog, attach.Options{}, nil)
	var reason *attach.StoppedError
	if !errors.As(stopped.err, &reason) || !reason.CollectRequired || stopped.after == "" || len(stopped.of(record.TypeEnd)) != 0 {
		t.Fatalf("uncollected task: %+v %v", stopped.records, stopped.err)
	}
	left.collect()
	resumed := left.watchAll(attach.Options{After: stopped.after})
	if resumed.exit != 0 || len(resumed.of(record.TypeResult)) != 1 || resumed.last().End == nil {
		t.Fatalf("after collection: exit %d, %+v", resumed.exit, resumed.records)
	}
}

func TestATaskWhoseRecordsProveNothingIsNeverCalledEnded(t *testing.T) {
	t.Parallel()
	t.Run("runner lost", func(t *testing.T) {
		t.Parallel()
		live := launch(t, false)
		live.write(`{"say":["before"]}` + "\n")
		live.release()
		requireUnproven(t, live, activity.RunnerGone)
	})
	t.Run("never submitted", func(t *testing.T) {
		t.Parallel()
		requireUnproven(t, admit(t, false), activity.NotSubmitted)
	})
}

func requireUnproven(t *testing.T, live *liveTask, reason activity.Reason) {
	t.Helper()
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil)
	var stopped *attach.StoppedError
	if !errors.As(got.err, &stopped) || stopped.CollectRequired || stopped.State.Reason != reason {
		t.Fatalf("stopped with %v", got.err)
	}
	if got.after == "" || len(got.of(record.TypeEnd)) != 0 {
		t.Fatalf("cursor %q, records %+v", got.after, got.records)
	}
}

func TestASealedInteractiveTaskNeedsItsWholeJournal(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	live.ask("lost", "?")
	live.write("answer\n")
	live.finish(0)
	live.removeRecord("interaction/00000000000000000003.json")
	got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, nil)
	if !errors.Is(got.err, task.ErrEvidenceFault) || len(got.of(record.TypeEnd)) != 0 {
		t.Fatalf("a missing journal file was not reported: %v", got.err)
	}
}

func TestTheEndNamesWhatStayedOpen(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	live.ask("open", "still open?")
	_, err := live.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn", Text: "faster"})
	live.must(err)
	live.write("answer\n")
	live.writeError("warning\n")
	live.finish(0)
	end := live.watchAll(attach.Options{}).last().End
	if len(end.Unanswered) != 1 || end.Unanswered[0].ID != "open" || len(end.Undelivered) != 1 {
		t.Fatalf("end %+v", end)
	}
}

// A message that was written, or whose write is uncertain, may have arrived.
// Calling it undelivered would invite somebody to send it again.
func TestTheEndTellsAMessageThatMayHaveArrivedFromOneThatDidNot(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	for index, states := range [][]string{
		{},
		{"unknown"},
		{"unknown", "sent"},
		{"unknown", "sent", "acknowledged"},
		{"unknown", "rejected"},
	} {
		number := index + 1
		_, err := live.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: messageID(number), Kind: "steer", TurnID: "turn", Text: "faster"})
		live.must(err)
		live.deliver(number, states...)
	}
	live.write("answer\n")
	live.finish(0)
	end := live.watchAll(attach.Options{}).last().End
	if end == nil {
		t.Fatal("no end")
	}
	// The end refuses message 1, which nobody tried to write.
	unconfirmed := []string{messageID(2) + " unknown", messageID(3) + " sent"}
	undelivered := []string{messageID(1) + " rejected", messageID(5) + " rejected"}
	if !slices.Equal(statesOf(end.Unconfirmed), unconfirmed) || !slices.Equal(statesOf(end.Undelivered), undelivered) {
		t.Fatalf("unconfirmed %+v, undelivered %+v", end.Unconfirmed, end.Undelivered)
	}
}

func statesOf(deliveries []taskinteraction.InteractionDelivery) []string {
	var states []string
	for _, delivery := range deliveries {
		states = append(states, delivery.MessageID+" "+delivery.State)
	}
	return states
}

// A runner of the previous release declares no journal version.
func TestAJournalOfThePreviousReleaseIsWatchedToItsEnd(t *testing.T) {
	t.Parallel()
	old := admit(t, true)
	old.journalVersion = 0
	old.start()
	old.ask("open", "still open?")
	old.write("answer\n")
	old.finish(0)
	got := old.watchAll(attach.Options{})
	if len(got.of(record.TypeQuestion)) != 1 || got.last().End == nil || got.last().End.Unanswered != nil {
		t.Fatalf("%+v", got.last())
	}
}

// While the runner still holds the task a result can already be final.
func TestAResultIsNotHeldBackByABusyRunner(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write("answer\n")
	live.seal(0)
	live.publish()
	got := live.watchAll(attach.Options{})
	if got.exit != 0 || got.last().End == nil || got.last().End.Continuation == nil {
		t.Fatalf("exit %d, %+v", got.exit, got.last())
	}
	if got.last().End.Continuation.Resumable {
		t.Fatal("a task that is still held was offered for continuation")
	}
}
