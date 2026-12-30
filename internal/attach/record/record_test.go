package record

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

// \u0001 is six bytes in JSON, the most that one byte of text can need.
func worst(length int) string { return strings.Repeat("\x01", length) }

func openQuestion(length int) taskinteraction.InteractionRequest {
	return taskinteraction.InteractionRequest{Questions: []taskinteraction.InteractionQuestion{{Text: strings.Repeat("x", length)}}}
}

func TestTheLargestRecordsFit(t *testing.T) {
	exit := 1
	cursor := strings.Repeat("c", 4096)
	diagnostics := make([]taskdiagnostic.OutputDiagnostic, taskdiagnostic.MaxOutputDiagnostics)
	for index := range diagnostics {
		diagnostics[index] = taskdiagnostic.OutputDiagnostic{Code: worst(64), Message: worst(512), Field: worst(128)}
	}
	for name, sent := range map[string]Record{
		"text": {Type: TypeOutput, Output: &display.Output{Text: &display.Text{Item: worst(display.MaxNameBytes), Text: worst(display.MaxTextBytes)}}},
		"tool": {Type: TypeOutput, Output: &display.Output{Tool: &display.Tool{
			Item: worst(display.MaxNameBytes), Name: worst(display.MaxNameBytes), Summary: worst(display.MaxSummaryBytes), ExitCode: &exit,
			Output: &display.ToolOutput{Tail: worst(display.MaxTextBytes)},
		}}},
		"native": {Type: TypeNative, Native: &Native{Data: make([]byte, MaxDataBytes)}},
		"result": {Type: TypeResult, Result: &Result{Data: make([]byte, MaxDataBytes)}},
		// The journal refuses larger events and states when they are written.
		"question": {Type: TypeQuestion, Question: &Question{InteractionRequest: openQuestion(512 << 10)}},
		"state":    {Type: TypeState, State: &State{Questions: []taskinteraction.InteractionRequest{openQuestion(256 << 10)}}},
		"open end": {Type: TypeEnd, End: &End{Diagnostics: diagnostics, Unanswered: []taskinteraction.InteractionRequest{openQuestion(256 << 10)}}},
		"end":      {Type: TypeEnd, End: &End{Diagnostics: diagnostics}},
	} {
		sent.Cursor = cursor
		line, err := sent.Encode()
		if err != nil || strings.Count(string(line), "\n") != 1 || line[len(line)-1] != '\n' {
			t.Errorf("%s: %d bytes, %v", name, len(line), err)
		}
	}
	if _, err := (Record{Error: &Error{Message: worst(MaxBytes)}}).Encode(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a record over the limit was sent: %v", err)
	}
}

func TestQuestionsKeepTheirPublicFields(t *testing.T) {
	line, err := Record{Type: TypeQuestion, TaskID: "t", Question: &Question{Sequence: 7, InteractionRequest: taskinteraction.InteractionRequest{ID: "q", TurnID: "turn"}}}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err = json.Unmarshal(line, &got); err != nil {
		t.Fatal(err)
	}
	question, ok := got["question"].(map[string]any)
	if !ok || got["schema_version"] != float64(1) || got["type"] != "question" || question["sequence"] != float64(7) || question["id"] != "q" {
		t.Fatalf("got %s", line)
	}
	if line, err = (Record{Type: TypeState, State: &State{Activity: activity.State{Name: activity.Working}}}).Encode(); err != nil || !strings.Contains(string(line), `"activity":{"state":"working"}`) {
		t.Fatalf("got %s %v", line, err)
	}
}
