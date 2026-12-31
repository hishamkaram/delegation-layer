package question

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/stdoutline"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

// nativeText is the error member of a sealed OpenCode 2.6.6 tool call update.
const nativeText = `"The question couldn't be shown to the user in this client. Continue without an answer: make reasonable assumptions and state them, or ask the user in your reply if you can't proceed."`

func value(text string) providerjson.Value {
	return providerjson.Value{Reader: strings.NewReader(text), End: int64(len(text))}
}

func update(status, output string) string {
	return fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":%s,"kind":"other","title":"question","rawInput":{"questions":[{"question":"PRIVATE-CANARY"}]},"rawOutput":%s}`, status, output)
}

func failed(errorText string) string { return update(`"failed"`, `{"error":`+errorText+`}`) }

func TestObserverRecognizesOnlyTheUnshownQuestionReport(t *testing.T) {
	escaped := strings.Replace(strings.Replace(nativeText, "T", `\u0054`, 1), "'", `\u0027`, 1)
	cases := map[string]struct {
		update string
		want   bool
	}{
		"native report":        {failed(nativeText), true},
		"equal escaped text":   {failed(escaped), true},
		"only the used fields": {`{"status":"failed","rawOutput":{"error":` + nativeText + `}}`, true},
		"with metadata":        {update(`"failed"`, `{"metadata":{"error":"other"},"error":`+nativeText+`}`), true},
		"one changed letter":   {failed(strings.Replace(nativeText, "shown", "shewn", 1)), false},
		"shorter text":         {failed(strings.Replace(nativeText, "proceed.", "proceed", 1)), false},
		"longer text":          {failed(strings.Replace(nativeText, "proceed.", "proceed. More.", 1)), false},
		"oversized text":       {failed(`"` + strings.Repeat("x", 1<<20) + `"`), false},
		"denied question":      {failed(`"Permission denied: question"`), false},
		"abandoned question":   {failed(`"Cancelled"`), false},
		"completed call":       {update(`"completed"`, `{"error":`+nativeText+`}`), false},
		"running call":         {update(`"in_progress"`, `{"error":`+nativeText+`}`), false},
		"text elsewhere":       {update(`"failed"`, `{"output":`+nativeText+`}`), false},
		"text as output":       {update(`"failed"`, nativeText), false},
		"no status":            {`{"rawOutput":{"error":` + nativeText + `}}`, false},
		"no output":            {`{"status":"failed"}`, false},
		"null status":          {update(`null`, `{"error":`+nativeText+`}`), false},
		"null output":          {update(`"failed"`, `null`), false},
		"null error":           {failed(`null`), false},
		"error object":         {failed(`{"message":` + nativeText + `}`), false},
		"duplicate status":     {`{"status":"failed","status":"failed","rawOutput":{"error":` + nativeText + `}}`, false},
		"duplicate error":      {update(`"failed"`, `{"error":`+nativeText+`,"error":`+nativeText+`}`), false},
		"not an object":        {`[]`, false},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			observer := &Observer{}
			at := stdoutline.Location{Line: 7, Offset: 512}
			observer.Observe(value(testCase.update), at)
			if err := observer.Fault(); err != nil {
				t.Fatalf("unusable tool data became a read fault: %v", err)
			}
			if got := observer.First() == at; got != testCase.want || (!got && observer.First() != stdoutline.Location{}) {
				t.Fatalf("first=%+v want report=%t", observer.First(), testCase.want)
			}
			if got := len(observer.Diagnostics()) == 1; got != testCase.want {
				t.Fatalf("diagnostics=%+v want report=%t", observer.Diagnostics(), testCase.want)
			}
		})
	}
}

func TestObserverLocatesTheFirstReportWithoutItsText(t *testing.T) {
	observer := &Observer{}
	for index, text := range []string{failed(`"Cancelled"`), failed(nativeText), failed(nativeText)} {
		observer.Observe(value(text), stdoutline.Location{Line: uint64(index + 1), Offset: int64(index * 100)})
	}
	diagnostics := observer.Diagnostics()
	if len(diagnostics) != 1 || diagnostics[0].Code != "question_unshown" || diagnostics[0].Event != 2 || diagnostics[0].Offset != 100 || !strings.Contains(diagnostics[0].Message, "line 2 ") {
		t.Fatalf("diagnostics=%+v want one question_unshown at line 2 offset 100", diagnostics)
	}
	if err := outputdiagnostic.ValidateOutputDiagnostics(diagnostics); err != nil {
		t.Fatal(err)
	}
	var native string
	if err := json.Unmarshal([]byte(nativeText), &native); err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf("%+v", diagnostics); strings.Contains(text, "PRIVATE-CANARY") || strings.Contains(text, native) {
		t.Fatalf("diagnostics copied provider text: %s", text)
	}
}

// faultReader fails every read that reaches offset at.
type faultReader struct {
	*bytes.Reader
	at  int64
	err error
}

func (r *faultReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset <= r.at && r.at < offset+int64(len(p)) {
		return 0, r.err
	}
	return r.Reader.ReadAt(p, offset)
}

func TestObserverKeepsAnEvidenceReadFailure(t *testing.T) {
	text := failed(nativeText)
	readErr := errors.New("disk read failed")
	reader := &faultReader{Reader: bytes.NewReader([]byte(text)), at: int64(strings.Index(text, "couldn't")), err: readErr}
	observer := &Observer{}
	observer.Observe(providerjson.Value{Reader: reader, End: int64(len(text))}, stdoutline.Location{Line: 1})
	observer.Observe(value(text), stdoutline.Location{Line: 2})
	if !errors.Is(observer.Fault(), readErr) || observer.First() != (stdoutline.Location{}) || observer.Diagnostics() != nil {
		t.Fatalf("fault=%v first=%+v diagnostics=%+v", observer.Fault(), observer.First(), observer.Diagnostics())
	}
}

func TestNilObserverReportsNothing(t *testing.T) {
	var observer *Observer
	observer.Observe(value(failed(nativeText)), stdoutline.Location{Line: 1})
	if observer.Fault() != nil || observer.First() != (stdoutline.Location{}) || observer.Diagnostics() != nil {
		t.Fatal("a nil observer reported something")
	}
}
