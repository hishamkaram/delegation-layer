package block

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func shown(b *Block) []string {
	var lines []string
	for index := range b.Height() {
		lines = append(lines, b.Row(index).Text)
	}
	return lines
}

func entry(sent ...record.Record) *conversation.Entry {
	read := conversation.New()
	for _, one := range sent {
		read.Apply(one)
	}
	return read.Entries()[len(read.Entries())-1]
}

func asks(questions ...taskinteraction.InteractionQuestion) record.Record {
	return record.Record{Question: &record.Question{Sequence: 4, InteractionRequest: taskinteraction.InteractionRequest{ID: "r", Questions: questions}}}
}

func color() taskinteraction.InteractionQuestion {
	return taskinteraction.InteractionQuestion{ID: "color", Text: "Which color?", Choices: []choice.Choice{{Label: "Dark blue", Value: "b"}, {Label: "Red", Value: "r"}}}
}

func replies(message taskinteraction.InteractionMessage) record.Record {
	message.ID, message.Kind, message.RequestID = "m", "reply", "r"
	return record.Record{Message: &record.Message{Sequence: 5, InteractionMessage: message}}
}

func TestAnAnswerShowsTheLabelsThatThePersonPicked(t *testing.T) {
	size := taskinteraction.InteractionQuestion{ID: "size", Text: "Which size?", FreeText: true, Optional: true}
	for name, test := range map[string]struct {
		questions []taskinteraction.InteractionQuestion
		message   taskinteraction.InteractionMessage
		want      string
	}{
		"choice":      {[]taskinteraction.InteractionQuestion{color()}, taskinteraction.InteractionMessage{Answers: map[string][]string{"color": {"b"}}}, "Dark blue"},
		"one skipped": {[]taskinteraction.InteractionQuestion{color(), size}, taskinteraction.InteractionMessage{Answers: map[string][]string{"color": {"r"}}}, "(1) Red\n(2) (skipped)"},
		"declined":    {[]taskinteraction.InteractionQuestion{color()}, taskinteraction.InteractionMessage{Action: "decline"}, "Declined to answer."},
		"cancelled":   {[]taskinteraction.InteractionQuestion{color()}, taskinteraction.InteractionMessage{Action: "cancel"}, "Cancelled the question."},
	} {
		lines := shown(New(entry(asks(test.questions...), replies(test.message)), 60))
		if got := strings.Join(lines[2:], "\n"); got != test.want || lines[1] != "Answer from unknown author · saved, not delivered" {
			t.Errorf("%s: %q", name, lines)
		}
	}
}

func TestDeliveryNeverClaimsMoreThanIsKnown(t *testing.T) {
	for state, want := range map[string]string{
		"queued": "saved, not delivered", "sent": "sent, not confirmed", "unknown": "delivery not confirmed",
		"acknowledged": "delivered", "rejected": "not delivered: the turn ended",
	} {
		message := taskinteraction.InteractionMessage{ID: "m", Kind: "steer", Text: "Use tabs.", Author: "tui"}
		delivered := taskinteraction.InteractionDelivery{MessageID: "m", State: state, Reason: "the turn ended"}
		lines := shown(New(entry(record.Record{Message: &record.Message{InteractionMessage: message}}, record.Record{Delivery: &record.Delivery{InteractionDelivery: delivered}}), 80))
		if !slices.Equal(lines, []string{"", "Guidance from tui · " + want, "Use tabs."}) {
			t.Errorf("%s: %q", state, lines)
		}
	}
}

func TestAStepShowsHowItEndedAndTheEndOfItsOutput(t *testing.T) {
	exit := 2
	step := display.Tool{Item: "1", Name: "command", Status: display.Failed, Summary: "make test", ExitCode: &exit, Output: &display.ToolOutput{Bytes: 5000, Tail: "one\ntwo\nthree\nfour\n"}}
	b := New(entry(record.Record{Output: &display.Output{Tool: &step}}), 40)
	if want := []string{"• command: make test", "  failed · exit 2 · 4.9 KiB of output", "  │ two", "  │ three", "  │ four"}; !slices.Equal(shown(b), want) {
		t.Fatalf("%q", shown(b))
	}
	if b.Row(0).Role != ui.RoleNegative {
		t.Fatal("a failed step looks like any other")
	}
}

func TestARejectedResultSaysWhy(t *testing.T) {
	for name, test := range map[string]struct {
		reasons []taskdiagnostic.OutputDiagnostic
		want    []string
	}{
		"place known": {
			[]taskdiagnostic.OutputDiagnostic{{Code: "invalid_json", Message: "The output is not JSON.", Field: "result", Event: 3, Offset: 120}, {Code: "no_result", Message: "No result came."}},
			[]string{"- The output is not JSON. (invalid_json, field result, event 3, byte 120)", "- No result came. (no_result)"},
		},
		"no reason": {nil, []string{"No reason was recorded."}},
	} {
		lines := shown(New(entry(record.Record{End: &record.End{Verdict: "rejected", Diagnostics: test.reasons}}), 100))
		if !slices.Equal(lines, append([]string{"", "Result rejected"}, test.want...)) {
			t.Errorf("%s: %q", name, lines)
		}
	}
}

func TestEveryKindFitsTheWidth(t *testing.T) {
	long := strings.Repeat("wide 你好 word ", 30) + "\x1b[31mred\x1b[0m"
	step := display.Tool{Item: "1", Name: "command", Status: display.Completed, Summary: long, SummaryTruncated: true, Output: &display.ToolOutput{Bytes: 9, Tail: long}}
	asked := color()
	asked.Text, asked.Choices[0].Label = long, long
	guidance := taskinteraction.InteractionMessage{ID: "m", Kind: "steer", Text: long, Author: long[:100]}
	for name, sent := range map[string]record.Record{
		"speech":      {Output: &display.Output{Text: &display.Text{Item: "1", Mode: display.Append, Part: 1, Text: long}}},
		"result":      {Result: &record.Result{Data: []byte(long)}},
		"step":        {Output: &display.Output{Tool: &step}},
		"notice":      {Output: &display.Output{Notice: &display.Notice{Level: display.Error, Text: long, Truncated: true}}},
		"undescribed": {Output: &display.Output{Unknown: &display.Unknown{Name: long}}},
		"skipped":     {Omitted: &record.Omitted{StdoutBytes: 3 << 20}},
		"question":    asks(asked),
		"rejected":    {End: &record.End{Verdict: "rejected", Diagnostics: []taskdiagnostic.OutputDiagnostic{{Code: "code", Message: long}}}},
		"message":     {Message: &record.Message{InteractionMessage: guidance}},
	} {
		b := New(entry(sent), 80)
		for _, width := range []int{80, 36, 9, 2} {
			b.Refresh(width)
			if b.Height() == 0 {
				t.Errorf("%s shows nothing", name)
			}
			for _, line := range shown(b) {
				if ansi.StringWidth(line) > width || strings.ContainsAny(line, "\x1b\n") {
					t.Errorf("%s at width %d: %q", name, width, line)
				}
			}
		}
	}
}

func TestTextThatGrowsEqualsTextThatCameWhole(t *testing.T) {
	read := conversation.New()
	add := func(text string) {
		read.Apply(record.Record{Output: &display.Output{Text: &display.Text{Item: "1", Mode: display.Append, Part: 1, Text: text}}})
	}
	add("The first ")
	grown := New(read.Entries()[0], 12)
	for _, more := range []string{"wor", "ds and\n", "then \x1b[3", "1mmore"} {
		add(more)
		grown.Refresh(12)
	}
	if whole := New(read.Entries()[0], 12); !slices.Equal(shown(grown), shown(whole)) || grown.Height() != 5 {
		t.Fatalf("%q, whole %q", shown(grown), shown(whole))
	}
}
