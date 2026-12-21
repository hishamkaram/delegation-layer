package printstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printrecord "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/record"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

type recordEvidence struct{ stdout, stderr string }

func (e recordEvidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	if stream == predicate.Stdout {
		return consume(strings.NewReader(e.stdout))
	}
	return consume(strings.NewReader(e.stderr))
}

func TestRecordReferencesBumpWithoutChangingHistoricalRevision(t *testing.T) {
	current := NewRecordPrintInterpreter(config.ModeWorkspaceWrite).Reference()
	historical := NewHistoricalRecordPrintInterpreter(config.ModeWorkspaceWrite).Reference()
	wantCurrent := predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: config.ModeWorkspaceWrite, Version: "print-record-v2", SHA256: "54713d2c06eef693c09d8f08419f6dd2fd4f4802742e71d113df0dfbf1f9c43f"}
	wantHistorical := predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: config.ModeWorkspaceWrite, Version: "print-record-v1", SHA256: "5497017cbe63b0a4181b1b764523f30b9e0ae0230d79c15852c945e9fbfef4b7"}
	if current != wantCurrent || historical != wantHistorical || current.Equal(historical) {
		t.Fatalf("record references changed unexpectedly: current=%+v historical=%+v", current, historical)
	}
}

func TestRecordAuthenticationFailureUsesStableReasonAndBooleanOnly(t *testing.T) {
	stdout := `{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out"}`
	document, err := providerjson.Document(strings.NewReader(stdout))
	if err != nil {
		t.Fatal(err)
	}
	env, _, _, err := printrecord.Decode(document)
	if err != nil || !env.AuthenticationUnavailable || env.ErrorText != "" {
		t.Fatalf("record auth classification=%+v err=%v", env, err)
	}

	interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
	result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout, stderr: printcontract.AuthenticationErrorText}, io.Discard)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalAuthenticationUnavailable || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != refusalAuthenticationUnavailable {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if strings.Contains(fmt.Sprint(result), printcontract.AuthenticationErrorText) {
		t.Fatalf("raw authentication error was published: %+v", result)
	}
	if err = taskinterpretation.ValidateInterpretation(result); err != nil {
		t.Fatal(err)
	}
}

func TestRecordAuthenticationClassificationRequiresExactEnvelope(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		stderr string
		want   string
	}{
		{name: "similar error text", stdout: `{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed"}`, want: "provider-failed: status=ERROR"},
		{name: "success status", stdout: `{"conversation_id":"","status":"SUCCESS","response":"","error":"authentication failed or timed out"}`, want: refusalIdentityMismatch},
		{name: "nonempty response", stdout: `{"conversation_id":"","status":"ERROR","response":"answer","error":"authentication failed or timed out"}`, want: "provider-failed: status=ERROR"},
		{name: "whitespace response", stdout: `{"conversation_id":"","status":"ERROR","response":" ","error":"authentication failed or timed out"}`, want: "provider-failed: status=ERROR"},
		{name: "nonempty conversation", stdout: `{"conversation_id":"` + agyfixture.Conversation + `","status":"ERROR","response":"","error":"authentication failed or timed out"}`, want: "provider-failed: status=ERROR"},
		{name: "stderr only", stdout: `{"conversation_id":"","status":"ERROR","response":""}`, stderr: printcontract.AuthenticationErrorText, want: "provider-failed: status=ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
			result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: tc.stdout, stderr: tc.stderr}, io.Discard)
			if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != tc.want || result.Refusal == refusalAuthenticationUnavailable {
				t.Fatalf("result=%+v err=%v want=%q", result, err, tc.want)
			}
		})
	}
}

func TestRecordEnvelopeExtensionsAndAccounting(t *testing.T) {
	for _, usage := range []string{`{"input_tokens":1,"new_usage":{"id":1,"id":2}}`, `{"input_tokens":"unavailable"}`, `{"input_tokens":1,"input_tokens":2}`} {
		t.Run(usage, func(t *testing.T) {
			interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
			stdout := `{"response":"answer","conversation_id":"` + agyfixture.Conversation + `","extension":{"id":1,"id":2},"usage":` + usage + `,"status":"SUCCESS"}`
			var answer bytes.Buffer
			result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout}, &answer)
			if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != "answer" {
				t.Fatalf("result=%+v answer=%q err=%v", result, answer.String(), err)
			}
			if strings.Contains(usage, "unavailable") || strings.Count(usage, "input_tokens") == 2 {
				if len(result.Usage) != 0 || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "optional_usage_unavailable" {
					t.Fatalf("invalid accounting not isolated: %+v", result)
				}
			}
			if err = taskinterpretation.ValidateInterpretation(result); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRecordEnvelopeDoesNotReportEmptyUsage(t *testing.T) {
	for _, usage := range []string{`{}`, `{"unrecognized_tokens":1}`} {
		t.Run(usage, func(t *testing.T) {
			interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
			stdout := `{"response":"answer","conversation_id":"` + agyfixture.Conversation + `","usage":` + usage + `,"status":"SUCCESS"}`
			result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout}, io.Discard)
			if err != nil || result.Verdict != task.VerdictCommitted || len(result.Usage) != 0 {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestRecordEnvelopeRejectsAuthorityAmbiguity(t *testing.T) {
	for _, fields := range []string{`"status":"SUCCESS","status":"SUCCESS"`, `"status":"SUCCESS","STATUS":"ERROR"`, `"status":"SUCCESS","extension":{"bad":[1,]}`} {
		interpreter := NewRecordPrintInterpreter(config.ModeReadOnly)
		stdout := `{"response":"answer","conversation_id":"` + agyfixture.Conversation + `",` + fields + `}`
		result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout}, io.Discard)
		if err != nil || result.Verdict != task.VerdictRejected {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
}

func TestRecordEnvelopeStreamsLargeAnswerAndDiscardsLargeExtension(t *testing.T) {
	interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
	large := strings.Repeat("a", 32<<20)
	stdout := `{"extension":"` + large + `","response":"` + large + `","status":"SUCCESS","conversation_id":"` + agyfixture.Conversation + `"}`
	writer := &boundedRecordWriter{}
	result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout}, writer)
	if err != nil || result.Verdict != task.VerdictCommitted || writer.count != len(large) || writer.max > 32<<10 {
		t.Fatalf("result=%+v writer=%+v err=%v", result, writer, err)
	}
}

type boundedRecordWriter struct{ count, max int }

func (w *boundedRecordWriter) Write(p []byte) (int, error) {
	w.count += len(p)
	w.max = max(w.max, len(p))
	return len(p), nil
}

func TestRecordRecoveryPreservesSourcePredicate(t *testing.T) {
	stdout := `{"response":"recovered","conversation_id":"` + agyfixture.Conversation + `","extension":{"id":1,"id":2},"status":"SUCCESS"}`
	value := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
	interpreter, ok := value.(recordPrintInterpreter)
	if !ok {
		t.Fatalf("current record interpreter has type %T", value)
	}
	for _, source := range []predicateref.PredicateRef{
		NewCurrentPrintInterpreter().Reference(),
		NewHistoricalCurrentPrintInterpreterForMode(config.ModeWorkspaceWrite).Reference(),
		NewPrintInterpreter().Reference(),
	} {
		t.Run(source.Version, func(t *testing.T) {
			input := predicate.Input{Seal: validSeal(source)}
			var answer bytes.Buffer
			result, err := interpreter.Recover(input, recordEvidence{stdout: stdout}, &answer)
			if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != "recovered" || !input.Seal.Predicate.Equal(source) {
				t.Fatalf("result=%+v error=%v source=%+v", result, err, input.Seal.Predicate)
			}
		})
	}
	input := predicate.Input{Seal: validSeal(interpreter.Reference())}
	if _, err := interpreter.Recover(input, recordEvidence{stdout: stdout}, io.Discard); err == nil {
		t.Fatal("same revision recovery must be unsupported")
	}
}

func TestHistoricalRecordReplayPreservesProviderFailureSemantics(t *testing.T) {
	interpreter := NewHistoricalRecordPrintInterpreter(config.ModeWorkspaceWrite)
	stdout := `{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out"}`
	result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout}, io.Discard)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != "provider-failed: status=ERROR" {
		t.Fatalf("historical result=%+v err=%v", result, err)
	}
}

func TestRecordEnvelopeReaderAndWriterFailuresAreOperational(t *testing.T) {
	interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
	stdout := `{"response":"answer","conversation_id":"` + agyfixture.Conversation + `","status":"SUCCESS"}`
	failure := errors.New("injected I/O failure")
	input := predicate.Input{Seal: validSeal(interpreter.Reference())}
	if _, err := interpreter.Evaluate(input, recordReadFaultEvidence{stdout: stdout, err: failure}, io.Discard); !errors.Is(err, failure) {
		t.Fatalf("record read error=%v", err)
	}
	var out bytes.Buffer
	evidence := recordReadFaultEvidence{stdout: stdout, err: failure, transient: true}
	if result, err := interpreter.Evaluate(input, evidence, &out); !errors.Is(err, failure) || out.Len() != 0 {
		t.Fatalf("first random read failed, verdict=%v answer bytes=%d err=%v", result.Verdict, out.Len(), err)
	}
	if _, err := interpreter.Evaluate(input, recordEvidence{stdout: stdout}, recordFailWriter{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("answer writer error=%v", err)
	}
}

type recordReadFaultEvidence struct {
	stdout    string
	err       error
	transient bool
}

func (e recordReadFaultEvidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	if stream == predicate.Stderr {
		return consume(strings.NewReader(""))
	}
	return consume(&recordFaultReader{Reader: strings.NewReader(e.stdout), err: e.err, transient: e.transient})
}

type recordFaultReader struct {
	*strings.Reader
	err       error
	transient bool
}

func (r *recordFaultReader) ReadAt(p []byte, off int64) (int, error) {
	if r.err == nil {
		return r.Reader.ReadAt(p, off)
	}
	err := r.err
	if r.transient {
		r.err = nil
	}
	return 0, err
}

type recordFailWriter struct{ err error }

func (w recordFailWriter) Write([]byte) (int, error) { return 0, w.err }

func TestRecordDiagnosticsDoNotExposeProviderValues(t *testing.T) {
	interpreter := NewRecordPrintInterpreter(config.ModeWorkspaceWrite)
	for _, stdout := range []string{
		`{"response":"secret-answer","conversation_id":"` + agyfixture.Conversation + `","status":"ERROR","error":"SECRET_API_KEY"}`,
		`{"response":"secret-answer","conversation_id":"SECRET_SESSION","status":"SUCCESS"}`,
		`{"response":"secret-answer","conversation_id":"` + agyfixture.Conversation + `","status":"SUCCESS","status":"SECRET_STATUS"}`,
	} {
		result, err := interpreter.Evaluate(predicate.Input{Seal: validSeal(interpreter.Reference())}, recordEvidence{stdout: stdout}, io.Discard)
		if err != nil || result.Verdict != task.VerdictRejected || len(result.Diagnostics) != 1 {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		if strings.Contains(fmt.Sprint(result.Diagnostics, result.Refusal), "SECRET") {
			t.Fatalf("native value leaked into diagnostic: %+v", result)
		}
		if err = taskinterpretation.ValidateInterpretation(result); err != nil {
			t.Fatal(err)
		}
	}
}
