package attach_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

type typist struct {
	t      *testing.T
	writer *os.File
}

func (w typist) write(text string) {
	w.t.Helper()
	if _, err := io.WriteString(w.writer, text); err != nil {
		w.t.Fatal(err)
	}
}

func (w typist) steer(number int, text string) {
	w.t.Helper()
	w.write(`{"kind":"steer","id":"` + messageID(number) + `","text":"` + text + `"}` + "\n")
}

func (w typist) close() {
	w.t.Helper()
	if err := w.writer.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		w.t.Error(err)
	}
}

func messageID(number int) string {
	digits := strconv.Itoa(number)
	return strings.Repeat("0", 32-len(digits)) + digits
}

// typing returns the options of a watch that takes messages for the task.
func (l *liveTask) typing(t *testing.T) (attach.Options, typist) {
	t.Helper()
	source, writer, err := os.Pipe()
	l.must(err)
	typed := typist{t, writer}
	t.Cleanup(func() {
		typed.close()
		if closeErr := source.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reader, err := input.NewReader(source)
	l.must(err)
	return attach.Options{Input: reader, Submit: func(ctx context.Context, line input.Line) record.Submission {
		answer := record.Submission{Line: line.Number, MessageID: line.Message.ID}
		if line.Err != nil {
			answer.Error = &record.Error{Code: "line", Message: line.Err.Error()}
			return answer
		}
		receipt, err := l.td.SubmitInteractionContext(ctx, line.Message, nil)
		if err != nil {
			answer.Error = &record.Error{Code: "refused", Message: err.Error()}
			return answer
		}
		answer.Delivery = &receipt.Delivery
		return answer
	}}, typed
}

func (l *liveTask) deliver(number int, states ...string) {
	l.t.Helper()
	for _, state := range states {
		l.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: messageID(number), State: state}})
	}
}

// The end of the input ends only the typing.
func TestAMessageIsAnsweredThenShown(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	options, typed := live.typing(t)
	typed.steer(1, "faster")
	got := live.watch(t.Context(), commonCatalog(t), options, func(sent record.Record) error {
		if sent.Type == record.TypeMessage {
			typed.close()
			live.deliver(1, "unknown", "acknowledged")
			live.write(`{"say":["after the input ended"]}` + "\n")
		}
		if sent.Type == record.TypeOutput {
			live.finish(0)
		}
		return nil
	})
	if got.err != nil || got.last().End == nil || len(got.last().End.Undelivered) != 0 {
		t.Fatalf("%v, %+v", got.err, got.last())
	}
	answers, messages := got.of(record.TypeSubmission), got.of(record.TypeMessage)
	if len(answers) != 1 || len(messages) != 1 || messages[0].Message.Text != "faster" {
		t.Fatalf("answers %+v, messages %+v", answers, messages)
	}
	if answer := answers[0].Submission; answer.Line != 1 || answer.Delivery == nil || answer.Delivery.State != "queued" || answer.Error != nil {
		t.Fatalf("answer %+v", answer)
	}
	// An answer belongs to this connection only. A watch that continues after
	// it gets the message, but not the answer.
	again := live.watchAll(attach.Options{After: answers[0].Cursor})
	if len(again.of(record.TypeSubmission)) != 0 || len(again.of(record.TypeMessage)) != 1 {
		t.Fatalf("continued watch: %+v", again.records)
	}
}

func TestAMessageAcceptedBeforeTheEndIsListedAsUndelivered(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	options, typed := live.typing(t)
	typed.steer(1, "faster")
	got := live.watch(t.Context(), commonCatalog(t), options, func(sent record.Record) error {
		if sent.Type == record.TypeSubmission {
			live.finish(0)
		}
		return nil
	})
	answers := got.of(record.TypeSubmission)
	if got.err != nil || len(answers) != 1 || answers[0].Submission.Delivery == nil {
		t.Fatalf("%v, %+v", got.err, answers)
	}
	if end := got.last().End; end == nil || len(end.Undelivered) != 1 || end.Undelivered[0].MessageID != messageID(1) {
		t.Fatalf("end %+v", end)
	}
}

// waitAtTheEnd writes these steers and this rest once the task has ended and let
// go, so that the watch only has to say so.
func waitAtTheEnd(t *testing.T, steers int, rest string) watched {
	t.Helper()
	live := launch(t, true)
	options, typed := live.typing(t)
	return live.watch(t.Context(), commonCatalog(t), options, func(sent record.Record) error {
		if sent.Type != record.TypeState {
			return nil
		}
		if sent.State.Activity.RunnerActive() {
			live.finish(0)
			return nil
		}
		for number := range steers {
			typed.steer(number, "too late")
		}
		typed.write(rest)
		return nil
	})
}

// Lines that wait when the task has ended are answered before the end, up to a
// limit and without another wait.
func TestLinesThatWaitAtTheEndAreRefusedBeforeIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		steers, answers int
		rest            string
	}{
		"nothing on an open pipe":   {},
		"a few lines":               {steers: 3, answers: 3},
		"more lines than the limit": {steers: 100, answers: 64},
		"an unfinished line":        {steers: 1, answers: 1, rest: `{"kind":`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := waitAtTheEnd(t, test.steers, test.rest)
			answers := got.of(record.TypeSubmission)
			if got.err != nil || got.last().End == nil || len(answers) != test.answers {
				t.Fatalf("%v, %d answers, last %+v", got.err, len(answers), got.last())
			}
			for _, answer := range answers {
				if refused := answer.Submission.Error; refused == nil || refused.Message != taskinteraction.ErrInteractionClosed.Error() {
					t.Fatalf("answer %+v, error %+v", answer.Submission, refused)
				}
			}
		})
	}
}

// A long line can still be on its way when the task ends. Its sender learns
// from the missing answer that it has to ask again.
func TestALineStillArrivingDoesNotHoldTheEnd(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	options, typed := live.typing(t)
	arriving, wrote := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(wrote)
		<-arriving
		// Nobody reads the rest of what a pipe does not hold.
		if _, err := typed.writer.WriteString(`{"kind":"steer","text":"` + strings.Repeat("x", 2<<20)); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Error(err)
		}
	}()
	got := live.watch(t.Context(), commonCatalog(t), options, func(sent record.Record) error {
		if sent.Type != record.TypeState {
			return nil
		}
		if sent.State.Activity.RunnerActive() {
			live.finish(0)
		} else {
			close(arriving)
		}
		return nil
	})
	typed.close()
	<-wrote
	if got.err != nil || got.last().End == nil {
		t.Fatalf("%v, %+v", got.err, got.last())
	}
}

func TestBrokenInputStopsTheWatchWithItsCursor(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	options, typed := live.typing(t)
	reader, err := input.NewReader(typed.writer)
	live.must(err)
	options.Input = reader
	typed.close()
	got := live.watch(t.Context(), commonCatalog(t), options, nil)
	var broken *input.ReadError
	if !errors.As(got.err, &broken) || got.after == "" || got.exit != 1 {
		t.Fatalf("exit %d, %v", got.exit, got.err)
	}
}
