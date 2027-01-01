package conversation_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/retention"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

func text(item string, mode display.Mode, part int, content string) record.Record {
	return record.Record{Output: &display.Output{Text: &display.Text{Item: item, Mode: mode, Part: part, Text: content}}}
}

func adds(item, content string) record.Record { return text(item, display.Append, 1, content) }

func tool(tool display.Tool) record.Record {
	return record.Record{Output: &display.Output{Tool: &tool}}
}

func request(sequence uint64, id string) taskinteraction.InteractionRequest {
	return taskinteraction.InteractionRequest{ID: id, Sequence: sequence, Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: "Which?", FreeText: true}}}
}

// open is the state while these questions wait.
func open(questions ...taskinteraction.InteractionRequest) record.Record {
	return record.Record{State: &record.State{Activity: activity.State{Name: activity.Working}, Accepts: []string{"watch", "reply", "steer"}, Questions: questions, Output: record.Common}}
}

func at(place int64) *int64 { return &place }

func asks(sequence uint64, id string) record.Record {
	asked := request(sequence, id)
	asked.Sequence = 0
	return record.Record{Question: &record.Question{Sequence: sequence, StdoutBytes: at(0), InteractionRequest: asked}}
}

func replies(sequence uint64, messageID, requestID string) record.Record {
	return record.Record{Message: &record.Message{Sequence: sequence, StdoutBytes: at(0), InteractionMessage: taskinteraction.InteractionMessage{ID: messageID, Kind: "reply", RequestID: requestID, Answers: map[string][]string{"q": {"blue"}}}}}
}

func steers(sequence uint64, messageID, content string) record.Record {
	return record.Record{Message: &record.Message{Sequence: sequence, StdoutBytes: at(0), InteractionMessage: taskinteraction.InteractionMessage{ID: messageID, Kind: "steer", Text: content}}}
}

func delivers(messageID, state string) record.Record {
	return record.Record{Delivery: &record.Delivery{InteractionDelivery: taskinteraction.InteractionDelivery{MessageID: messageID, State: state}}}
}

func read(records ...record.Record) *conversation.Conversation {
	read := conversation.New()
	for _, sent := range records {
		read.Apply(sent)
	}
	return read
}

// told is what a person reads, one line for each entry.
func told(read *conversation.Conversation) (lines []string) {
	for _, entry := range read.Entries() {
		switch entry.Kind {
		case conversation.Speech, conversation.Result:
			lines = append(lines, entry.TextFrom(0))
		case conversation.Rejected:
			for _, reason := range entry.Reasons {
				lines = append(lines, "rejected: "+reason.Message)
			}
		case conversation.Step:
			lines = append(lines, entry.Tool.Name+" "+entry.Tool.Status)
		case conversation.Question:
			lines = append(lines, fmt.Sprintf("ask %d open=%t reply=%s", entry.Asked.Request.Sequence, entry.Asked.Open, entry.Asked.Reply))
		case conversation.Message:
			answers := uint64(0)
			if entry.Sent.Answers != nil {
				answers = entry.Sent.Answers.Sequence
			}
			lines = append(lines, fmt.Sprintf("%s to %d %s", entry.Sent.Message.Kind, answers, entry.Sent.Delivery.State))
		case conversation.Notice, conversation.Undescribed:
			lines = append(lines, entry.Note.Text)
		case conversation.Skipped:
			lines = append(lines, fmt.Sprintf("skipped %d", entry.SkippedBytes))
		case conversation.OrderUnknown:
			lines = append(lines, "order unknown")
		}
	}
	return lines
}

func TestTextStandsWhereItWasWritten(t *testing.T) {
	for name, test := range map[string]struct {
		records []record.Record
		want    []string
	}{
		"pieces of one item":        {[]record.Record{open(), adds("a", "one "), adds("b", "other"), adds("a", "two")}, []string{"one two", "other"}},
		"finished text":             {[]record.Record{open(), adds("a", "dra"), text("a", display.Replace, 1, "final "), text("a", display.Replace, 2, "text")}, []string{"final text"}},
		"after a message":           {[]record.Record{open(), adds("a", "one"), steers(2, "m", "faster"), adds("a", "two")}, []string{"one", "steer to 0 queued", "two"}},
		"finished after a message":  {[]record.Record{open(), adds("a", "one"), steers(2, "m", "faster"), adds("a", "two"), text("a", display.Replace, 1, "onetwo")}, []string{"steer to 0 queued", "onetwo"}},
		"a step is updated":         {[]record.Record{open(), tool(display.Tool{Item: "t", Name: "shell", Status: display.Running}), adds("a", "one"), tool(display.Tool{Item: "t", Status: display.Failed})}, []string{"shell failed", "one"}},
		"text and step of one name": {[]record.Record{open(), adds("x", "one"), tool(display.Tool{Item: "x", Status: display.Ended}), adds("x", "two")}, []string{"onetwo", "tool ended"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := told(read(test.records...)); !slices.Equal(got, test.want) {
				t.Fatalf("told %q, want %q", got, test.want)
			}
		})
	}
}

func TestAnAnswerBelongsToTheQuestionThatWasOpen(t *testing.T) {
	first, second := request(2, "color"), request(5, "color")
	got := read(open(first), asks(2, "color"))
	if waiting := got.Waiting(); len(waiting) != 1 || waiting[0].Sequence != 2 {
		t.Fatalf("waiting %+v", waiting)
	}
	got.Apply(replies(3, "m1", "color"))
	got.Apply(delivers("m1", "rejected"))
	if len(got.Waiting()) != 0 {
		t.Fatal("a question took two answers")
	}
	// The state knows the next question before its record arrives.
	got.Apply(open(second))
	if len(got.Waiting()) != 0 {
		t.Fatal("a question waits before anybody can read it")
	}
	got.Apply(asks(5, "color"))
	if waiting := got.Waiting(); len(waiting) != 1 || waiting[0].Sequence != 5 {
		t.Fatalf("waiting %+v", waiting)
	}
	got.Apply(replies(6, "m2", "color"))
	want := []string{"ask 2 open=false reply=m1", "reply to 2 rejected", "ask 5 open=true reply=m2", "reply to 5 queued"}
	if lines := told(got); !slices.Equal(lines, want) {
		t.Fatalf("told %q", lines)
	}
}

func TestAnUnknownOrderIsSaidOnce(t *testing.T) {
	asked, answered := asks(2, "a"), replies(3, "m", "a")
	asked.Question.StdoutBytes, answered.Message.StdoutBytes = nil, nil
	if lines := told(read(open(), asked, answered)); lines[0] != "order unknown" || len(lines) != 3 {
		t.Fatalf("told %q", lines)
	}
	native := open()
	native.State.Output = record.NativeOnly
	if lines := told(read(native, asked)); len(lines) != 1 {
		t.Fatalf("without output, told %q", lines)
	}
}

func TestTheEndSettlesWhatWasOpen(t *testing.T) {
	result := record.Record{Result: &record.Result{Data: []byte("do")}}
	rest := record.Record{Result: &record.Result{Data: []byte("ne")}}
	end := record.Record{End: &record.End{
		Undelivered: []taskinteraction.InteractionDelivery{{MessageID: "m", State: "rejected"}},
		Unconfirmed: []taskinteraction.InteractionDelivery{{MessageID: "n", State: "unknown"}},
	}}
	got := read(open(request(2, "a")), adds("x", "work"), asks(2, "a"), steers(3, "m", "faster"), steers(4, "n", "slower"), adds("y", "done\n"), result, rest, end)
	want := []string{"work", "ask 2 open=false reply=", "steer to 0 rejected", "steer to 0 unknown", "done"}
	if lines := told(got); !slices.Equal(lines, want) || len(got.Waiting()) != 0 || !got.Closed() {
		t.Fatalf("told %q, waiting %v", lines, got.Waiting())
	}
	if got = read(open(), adds("y", "other"), result, end); len(got.Entries()) != 2 {
		t.Fatalf("told %q", told(got))
	}
}

func TestOnlyARejectedResultIsExplained(t *testing.T) {
	reasons := []taskdiagnostic.OutputDiagnostic{{Code: "no_result", Message: "No result came."}}
	for verdict, want := range map[string][]string{"rejected": {"work", "rejected: No result came."}, "committed": {"work"}, "": {"work"}} {
		if lines := told(read(open(), adds("x", "work"), record.Record{End: &record.End{Verdict: verdict, Diagnostics: reasons}})); !slices.Equal(lines, want) {
			t.Errorf("%q told %q", verdict, lines)
		}
	}
}

func TestWhyNothingCanBeSent(t *testing.T) {
	refusing := open()
	refusing.State.Accepts = []string{"watch"}
	refusing.State.Unavailable = map[string]taskinteraction.UnavailableReason{"reply": taskinteraction.NotStarted, "steer": taskinteraction.NotStarted}
	if got := read(refusing); got.Refuses("steer") != taskinteraction.NotStarted || got.Closed() {
		t.Fatalf("%q, closed %t", got.Refuses("steer"), got.Closed())
	}
	finishing := open()
	finishing.State.Accepts = []string{"watch"}
	if got := read(finishing); got.Refuses("steer") != "" || !got.Closed() {
		t.Fatalf("%q, closed %t", got.Refuses("steer"), got.Closed())
	}
	if got := read(); got.Refuses("reply") != taskinteraction.NotReady || got.Closed() {
		t.Fatalf("before the first record: %q, closed %t", got.Refuses("reply"), got.Closed())
	}
	if got := read(open()); got.Refuses("reply") != "" || got.Closed() {
		t.Fatalf("%q, closed %t", got.Refuses("reply"), got.Closed())
	}
}

func requireBounded(t *testing.T, read *conversation.Conversation) {
	t.Helper()
	size := 0
	for _, entry := range read.Entries() {
		size += retention.TextCost([]byte(entry.TextFrom(0)))
	}
	if len(read.Entries()) > retention.MaxEntries || size > retention.MaxCost {
		t.Fatalf("%d entries that cost %d", len(read.Entries()), size)
	}
}

func TestALongConversationStaysBounded(t *testing.T) {
	line := strings.Repeat("x", 63) + "\n"
	for name, next := range map[string]func(int) record.Record{
		"many entries":   func(n int) record.Record { return adds(fmt.Sprint(n), "short") },
		"large entries":  func(n int) record.Record { return adds(fmt.Sprint(n/100), strings.Repeat(line, 64)) },
		"one long entry": func(int) record.Record { return adds("a", strings.Repeat(line, 64)) },
		"steps": func(n int) record.Record {
			return tool(display.Tool{Item: fmt.Sprint(n), Name: "shell", Output: &display.ToolOutput{Tail: strings.Repeat(line, 1000)}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := read(open(request(2, "early")), asks(2, "early"))
			for n := range 5000 {
				got.Apply(next(n))
				if n%250 == 0 {
					requireBounded(t, got)
				}
			}
			requireBounded(t, got)
			if !got.Trimmed() || got.Entries()[0].Kind == conversation.Question {
				t.Fatal("nothing was dropped")
			}
			// However long ago it was asked, it can still be answered.
			if waiting := got.Waiting(); len(waiting) != 1 || waiting[0].Sequence != 2 {
				t.Fatalf("waiting %+v", waiting)
			}
			got.Apply(open())
			if len(got.Waiting()) != 0 {
				t.Fatal("a closed question waits")
			}
		})
	}
}
