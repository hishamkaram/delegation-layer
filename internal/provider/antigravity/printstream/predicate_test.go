package printstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/envelope"
	printfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/fixture"
	printparser "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/parser"
	printtimeout "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/timeout"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func TestPrintReferenceAndContractDigest(t *testing.T) {
	ref := NewPrintInterpreter().Reference()
	want := predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: config.ModeWorkspaceWrite, Version: printcontract.Version, SHA256: "9aca4a6a639c18b8c4515445d8f004f2788c0f627264695cbb66357b5285d366"}
	if ref != want {
		t.Fatalf("reference = %+v, want %+v", ref, want)
	}
	if ref.Adapter != "antigravity:print" || ref.Mode != "workspace-write" || ref.Version != "1.2.2" {
		t.Fatalf("reference lost immutable provider contract: %+v", ref)
	}
	if !strings.HasSuffix(printcontract.Contract(), "\n") || taskdigest.ComputeSHA256([]byte(printcontract.Contract())) != ref.SHA256 {
		t.Fatal("contract digest or terminator changed")
	}
}

func TestCurrentPrintReferenceBindsContainmentMode(t *testing.T) {
	write := NewCurrentPrintInterpreter().Reference()
	readOnly := NewCurrentPrintInterpreterForMode(config.ModeReadOnly).Reference()
	if write.Mode != config.ModeWorkspaceWrite || readOnly.Mode != config.ModeReadOnly || write.Version != readOnly.Version || write.SHA256 != readOnly.SHA256 {
		t.Fatalf("mode-bound references changed contract identity unexpectedly: write=%+v read-only=%+v", write, readOnly)
	}
	want := predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: config.ModeWorkspaceWrite, Version: "1.2.2-auth3", SHA256: "66f07cc66de3106c3a0869b28c3ce315ecae53062f6a3b76db9b12eaa076a698"}
	if write != want {
		t.Fatalf("current reference=%+v want=%+v", write, want)
	}
	historical := NewHistoricalCurrentPrintInterpreterForMode(config.ModeWorkspaceWrite).Reference()
	if historical.Version != "1.2.2-auth2" || historical.SHA256 != "53f1b5368023953447088ecbd4fc36c1b431b0fb376cf76511ed70d943d8138a" {
		t.Fatalf("historical current reference changed: %+v", historical)
	}
}

func TestSuccessPayloadDecodesExactlyAndCopiesUsage(t *testing.T) {
	stdout := []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"  lead\nline\r\t☃ \"quoted\" \/ \\backslash \u0000 \ud83d\ude00  " ,"duration_seconds":1.250e+0,"num_turns":3,"usage":{"input_tokens":0,"output_tokens":25,"thinking_tokens":7,"cache_read_tokens":null,"total_tokens":32}}`)
	wantAnswer := "  lead\nline\r\t☃ \"quoted\" / \\backslash \x00 😀  "
	interp, answer, outReader, errReader, err := evaluateAntigravity(t, stdout, []byte("ordinary diagnostic\n"), nil, tasksession.SessionExpectation{}, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertCommittedInterpretation(t, interp, answer, wantAnswer)
	assertReportedUsage(t, interp)
	assertReadersDrained(t, outReader, errReader, len(stdout), len("ordinary diagnostic\n"))
}

func assertCommittedInterpretation(t *testing.T, interp taskinterpretation.Interpretation, answer []byte, wantAnswer string) {
	t.Helper()
	if interp.Verdict != task.VerdictCommitted || interp.Refusal != "" || string(answer) != wantAnswer {
		t.Fatalf("interpretation=%+v answer=%q", interp, answer)
	}
	wantSession := tasksession.SessionIdentity{Provider: config.ProviderAntigravityPrint, ConversationID: agyfixture.Conversation}
	if interp.Session == nil || *interp.Session != wantSession {
		t.Fatalf("session=%+v", interp.Session)
	}
}

func assertReportedUsage(t *testing.T, interp taskinterpretation.Interpretation) {
	t.Helper()
	if len(interp.Usage) != 1 {
		t.Fatalf("usage=%+v", interp.Usage)
	}
	usage := interp.Usage[0]
	if usage.Scope != taskusage.UsageScopeConversationCumulative || usage.Source != taskusage.UsageSourceProviderEnvelope || usage.Reliability != taskusage.UsageReliabilityReported {
		t.Fatalf("usage identity=%+v", usage)
	}
	assertCounter(t, "input", usage.InputTokens, 0)
	assertCounter(t, "output", usage.OutputTokens, 25)
	assertCounter(t, "thinking", usage.ThinkingTokens, 7)
	assertCounter(t, "total", usage.TotalTokens, 32)
	if usage.CacheReadTokens != nil {
		t.Fatalf("null cache counter became zero: %+v", usage)
	}
	assertCounter(t, "turns", usage.NumTurns, 3)
	if usage.DurationSeconds == nil || *usage.DurationSeconds != "1.250e+0" {
		t.Fatalf("duration=%v", usage.DurationSeconds)
	}
}

func assertReadersDrained(t *testing.T, stdout, stderr *printfixture.Reader, stdoutLength, stderrLength int) {
	t.Helper()
	if stdout.Offset != stdoutLength || !stdout.EOF || stderr.Offset != stderrLength || !stderr.EOF {
		t.Fatalf("evidence was not drained: stdout=%+v stderr=%+v", stdout, stderr)
	}
}

func TestLongResponseHasNoScannerLimit(t *testing.T) {
	response := strings.Repeat("界", 40*1024) + strings.Repeat("x", 17*1024) + "\n"
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	stdout := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, encoded, `,"usage":{}`)
	interp, answer, reader, _, err := evaluateAntigravity(t, stdout, nil, nil, tasksession.SessionExpectation{}, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictCommitted || !bytes.Equal(answer, []byte(response)) {
		t.Fatalf("verdict=%+v answer length=%d want=%d", interp, len(answer), len(response))
	}
	if reader.Offset != len(stdout) || !reader.EOF {
		t.Fatalf("long stdout was not drained: %+v", reader)
	}
	if len(interp.Usage) != 1 {
		t.Fatalf("empty usage object was discarded: %+v", interp.Usage)
	}
}

func TestLongUnicodeResponseKeepsWritesBounded(t *testing.T) {
	response := strings.Repeat("界", 20*1024)
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	writer := &trackingWriter{}
	interp, _, stdoutReader, stderrReader, err := evaluateAntigravityWithWriter(t, printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, encoded, ""), nil, nil, tasksession.SessionExpectation{}, nil, 1, writer)
	if err != nil || interp.Verdict != task.VerdictCommitted {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
	if writer.String() != response {
		t.Fatalf("answer length=%d want=%d", writer.Len(), len(response))
	}
	if writer.maxWrite > printenv.ResponseBufferBytes {
		t.Fatalf("response write exceeded fixed buffer: max=%d limit=%d", writer.maxWrite, printenv.ResponseBufferBytes)
	}
	if stdoutReader.Offset == 0 || !stdoutReader.EOF || !stderrReader.EOF {
		t.Fatalf("evidence was not drained: stdout=%+v stderr=%+v", stdoutReader, stderrReader)
	}
}

func TestUsagePresenceAndCumulativeResetArePreserved(t *testing.T) {
	withoutUsage := parseEnvelopeFixture(t, printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), ""))
	if usage := usageFromEnvelope(withoutUsage, taskusage.UsageReliabilityReported); usage != nil {
		t.Fatalf("missing usage became available: %+v", usage)
	}
	withNull := parseEnvelopeFixture(t, printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), `,"usage":null`))
	if usage := usageFromEnvelope(withNull, taskusage.UsageReliabilityReported); usage != nil {
		t.Fatalf("null usage became available: %+v", usage)
	}
	withZero := parseEnvelopeFixture(t, printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), `,"usage":{"total_tokens":0}`))
	zeroUsage := usageFromEnvelope(withZero, taskusage.UsageReliabilityReported)
	if len(zeroUsage) != 1 || zeroUsage[0].TotalTokens == nil || *zeroUsage[0].TotalTokens != 0 {
		t.Fatalf("explicit zero usage changed: %+v", zeroUsage)
	}
	for _, want := range []int64{120, 3} {
		parsed := parseEnvelopeFixture(t, printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), fmt.Sprintf(`,"usage":{"total_tokens":%d}`, want)))
		usage := usageFromEnvelope(parsed, taskusage.UsageReliabilityReported)
		if len(usage) != 1 || usage[0].TotalTokens == nil || *usage[0].TotalTokens != want || usage[0].Scope != taskusage.UsageScopeConversationCumulative {
			t.Fatalf("cumulative usage=%+v want=%d", usage, want)
		}
	}
}

func parseEnvelopeFixture(t *testing.T, data []byte) printenv.Envelope {
	t.Helper()
	parsed := printparser.Parse(bytes.NewReader(data), io.Discard)
	if parsed.Semantic != nil || parsed.Operation != nil {
		t.Fatalf("fixture parse failed: semantic=%v operation=%v", parsed.Semantic, parsed.Operation)
	}
	return parsed.Envelope
}

func TestMalformedUTF8IsRejectedAfterDrain(t *testing.T) {
	validPrefix := []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"`)
	cases := []struct {
		name string
		data []byte
	}{
		{name: "invalid byte", data: append(append([]byte{}, validPrefix...), append([]byte{0xff}, []byte(`"}`)...)...)},
		{name: "truncated sequence", data: append(append([]byte{}, validPrefix...), append([]byte{0xe2, 0x82}, []byte(`"}`)...)...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interp, _, reader, stderr, err := evaluateAntigravity(t, tc.data, []byte("stderr fully read"), nil, tasksession.SessionExpectation{}, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			if interp.Verdict != task.VerdictRejected || interp.Refusal != refusalInvalidOutput {
				t.Fatalf("interpretation=%+v", interp)
			}
			if reader.Offset != len(tc.data) || !reader.EOF || stderr.Offset != len("stderr fully read") || !stderr.EOF {
				t.Fatalf("semantic fault did not drain evidence: stdout=%+v stderr=%+v", reader, stderr)
			}
		})
	}
}

func TestEnvelopeGrammarRejectsDuplicatesUnknownTypesAndTrailingData(t *testing.T) {
	cases := []struct {
		name   string
		stdout []byte
	}{
		{name: "duplicate status", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","status":"SUCCESS","response":"answer"}`)},
		{name: "escaped duplicate status", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","st\u0061tus":"SUCCESS","status":"SUCCESS","response":"answer"}`)},
		{name: "duplicate usage counter", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","usage":{"input_tokens":1,"in\u0070ut_tokens":2}}`)},
		{name: "unknown field", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","extra":1}`)},
		{name: "missing response", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS"}`)},
		{name: "null status", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":null,"response":"answer"}`)},
		{name: "wrong response type", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":7}`)},
		{name: "wrong ID type", stdout: []byte(`{"conversation_id":7,"status":"SUCCESS","response":"answer"}`)},
		{name: "wrong usage type", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","usage":"later"}`)},
		{name: "fractional turns", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","num_turns":1.5}`)},
		{name: "negative counter", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","usage":{"output_tokens":-1}}`)},
		{name: "nonfinite duration", stdout: []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","duration_seconds":1e999}`)},
		{name: "second object", stdout: append(printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), ""), []byte(`{}`)...)},
		{name: "trailing scalar", stdout: append(printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), ""), []byte(`1`)...)},
		{name: "non JSON whitespace", stdout: append(printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), ""), []byte{0xc2, 0xa0}...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interp, _, reader, stderr, err := evaluateAntigravity(t, tc.stdout, []byte("diagnostic"), nil, tasksession.SessionExpectation{}, nil, 2)
			if err != nil {
				t.Fatal(err)
			}
			if interp.Verdict != task.VerdictRejected || interp.Refusal != refusalInvalidOutput {
				t.Fatalf("interpretation=%+v", interp)
			}
			if reader.Offset != len(tc.stdout) || !reader.EOF || stderr.Offset != len("diagnostic") || !stderr.EOF {
				t.Fatalf("evidence not drained: stdout=%+v stderr=%+v", reader, stderr)
			}
		})
	}

	valid := append(printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), ""), []byte(" \t\r\n")...)
	interp, answer, _, _, err := evaluateAntigravity(t, valid, nil, nil, tasksession.SessionExpectation{}, nil, 3)
	if err != nil || interp.Verdict != task.VerdictCommitted || string(answer) != "answer" {
		t.Fatalf("JSON whitespace positive control: interpretation=%+v answer=%q err=%v", interp, answer, err)
	}
}

func TestStatusExitAndSealErrorMatrix(t *testing.T) {
	valid := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), "")
	cases := []struct {
		name       string
		stdout     []byte
		stderr     []byte
		alter      func(*exitrecord.ProviderExitRecord)
		wantReason string
		wantUsage  string
	}{
		{name: "provider error diagnostic", stdout: printfixture.WithError(agyfixture.Conversation, printcontract.StatusError, "failed"), wantReason: refusalProviderFailed + ": status=ERROR: failed", wantUsage: taskusage.UsageReliabilityUnreliable},
		{name: "provider error without diagnostic", stdout: printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusError, []byte(`"answer"`), ""), wantReason: refusalProviderFailed + ": status=ERROR", wantUsage: ""},
		{name: "unknown status", stdout: printfixture.WithResponse(agyfixture.Conversation, "PAUSED", []byte(`"answer"`), `,"usage":{"total_tokens":2}`), wantReason: refusalInvalidOutput, wantUsage: taskusage.UsageReliabilityUnreliable},
		{name: "success with error payload", stdout: printfixture.WithError(agyfixture.Conversation, printcontract.StatusSuccess, "contradiction"), wantReason: refusalInvalidOutput, wantUsage: taskusage.UsageReliabilityUnreliable},
		{name: "nonzero exit", stdout: valid, alter: func(s *exitrecord.ProviderExitRecord) { s.ExitCode = 7 }, wantReason: refusalProviderFailed + ": exit_code=7", wantUsage: ""},
		{name: "signal exit observation", stdout: valid, alter: func(s *exitrecord.ProviderExitRecord) { s.ExitCode = -1 }, wantReason: refusalProviderFailed + ": exit_code=-1", wantUsage: ""},
		{name: "start failure", stdout: valid, alter: func(s *exitrecord.ProviderExitRecord) {
			s.InvocationState, s.Error, s.ExitCode = exitrecord.InvocationStartFailed, "launch failed", 1
		}, wantReason: refusalProviderFailed + ": start_failed", wantUsage: ""},
		{name: "sealed capture error", stdout: valid, alter: func(s *exitrecord.ProviderExitRecord) { s.Error = "capture failed" }, wantReason: refusalProviderFailed + ": seal_error", wantUsage: ""},
		{name: "empty success", stdout: printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`" \t\n"`), ""), wantReason: refusalIncompleteOutput, wantUsage: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interp, _, _, _, err := evaluateAntigravity(t, tc.stdout, tc.stderr, tc.alter, tasksession.SessionExpectation{}, nil, 4)
			if err != nil {
				t.Fatal(err)
			}
			if interp.Verdict != task.VerdictRejected || interp.Refusal != tc.wantReason {
				t.Fatalf("interpretation=%+v", interp)
			}
			if tc.wantUsage == "" && len(interp.Usage) != 0 {
				t.Fatalf("unexpected usage=%+v", interp.Usage)
			}
			if tc.wantUsage != "" && (len(interp.Usage) != 1 || interp.Usage[0].Reliability != tc.wantUsage) {
				t.Fatalf("usage=%+v want reliability=%q", interp.Usage, tc.wantUsage)
			}
		})
	}
}

func TestIdentityExpectationsAndRecordedIdentity(t *testing.T) {
	valid := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), "")
	cases := []struct {
		name     string
		expected tasksession.SessionExpectation
		recorded *tasksession.SessionIdentity
		alter    func(*exitrecord.ProviderExitRecord)
		want     string
	}{
		{name: "fresh", want: task.VerdictCommitted},
		{name: "exact continuation", expected: tasksession.SessionExpectation{Required: true, ID: agyfixture.Conversation}, want: task.VerdictCommitted},
		{name: "wrong continuation", expected: tasksession.SessionExpectation{Required: true, ID: "123e4567-e89b-12d3-a456-426614174001"}, want: refusalIdentityMismatch},
		{name: "matching recorded", recorded: &tasksession.SessionIdentity{Provider: config.ProviderAntigravityPrint, ConversationID: agyfixture.Conversation}, want: task.VerdictCommitted},
		{name: "wrong recorded provider", recorded: &tasksession.SessionIdentity{Provider: "fixture:test", ConversationID: agyfixture.Conversation}, want: refusalIdentityMismatch},
		{name: "wrong recorded ID", recorded: &tasksession.SessionIdentity{Provider: config.ProviderAntigravityPrint, ConversationID: "123e4567-e89b-12d3-a456-426614174001"}, want: refusalIdentityMismatch},
		{name: "malformed ID", want: refusalIdentityMismatch, alter: func(s *exitrecord.ProviderExitRecord) { _ = s }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout := valid
			if tc.name == "malformed ID" {
				stdout = printfixture.WithResponse("bad/id", printcontract.StatusSuccess, []byte(`"answer"`), "")
			}
			interp, _, _, _, err := evaluateAntigravity(t, stdout, nil, tc.alter, tc.expected, tc.recorded, 5)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == task.VerdictCommitted {
				if interp.Verdict != task.VerdictCommitted || interp.Session == nil {
					t.Fatalf("interpretation=%+v", interp)
				}
			} else if interp.Verdict != task.VerdictRejected || interp.Refusal != tc.want || interp.Session != nil {
				t.Fatalf("interpretation=%+v", interp)
			}
		})
	}
}

func TestTimeoutNearMissesAndWrongStream(t *testing.T) {
	for _, nearMiss := range [][]byte{
		[]byte("[agy] print timeou"),
		[]byte("[AGY] print timeout"),
		[]byte("[agy] print time-out"),
	} {
		found, err := printtimeout.Scan(&printfixture.Reader{Data: nearMiss, Chunk: 1})
		if err != nil || found {
			t.Fatalf("near miss %q found=%v err=%v", nearMiss, found, err)
		}
	}
	stdout := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(printfixture.Quote("answer "+printcontract.TimeoutMarker)), "")
	interp, answer, _, _, err := evaluateAntigravity(t, stdout, nil, nil, tasksession.SessionExpectation{}, nil, 2)
	if err != nil || interp.Verdict != task.VerdictCommitted || string(answer) != "answer "+printcontract.TimeoutMarker {
		t.Fatalf("stdout marker changed interpretation=%+v err=%v", interp, err)
	}
}

func TestTimeoutMarkerRefusesSuccessAndMarksUsageUnreliable(t *testing.T) {
	stdout := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), `,"usage":{"total_tokens":0}`)
	interp, _, _, _, err := evaluateAntigravity(t, stdout, []byte("prefix"+printcontract.TimeoutMarker+"suffix"), nil, tasksession.SessionExpectation{}, nil, 2)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalIncompleteOutput || len(interp.Usage) != 1 || interp.Usage[0].Reliability != taskusage.UsageReliabilityUnreliable {
		t.Fatalf("timeout interpretation=%+v err=%v", interp, err)
	}
}

func TestSemanticFaultAndWriterFaultDrainBothStreams(t *testing.T) {
	semanticStdout := append([]byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"answer","status":"SUCCESS"}`), bytes.Repeat([]byte("x"), 128*1024)...)
	interp, _, stdoutReader, stderrReader, err := evaluateAntigravity(t, semanticStdout, bytes.Repeat([]byte("e"), 64*1024), nil, tasksession.SessionExpectation{}, nil, 1)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalInvalidOutput {
		t.Fatalf("semantic interpretation=%+v err=%v", interp, err)
	}
	if stdoutReader.Offset != len(semanticStdout) || !stdoutReader.EOF || stderrReader.Offset != 64*1024 || !stderrReader.EOF {
		t.Fatalf("semantic fault did not drain streams: stdout=%+v stderr=%+v", stdoutReader, stderrReader)
	}

	longResponse, err := json.Marshal(strings.Repeat("answer", 20*1024))
	if err != nil {
		t.Fatal(err)
	}
	stdout := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, longResponse, "")
	writerErr := errors.New("answer writer failed")
	failing := &boundedFailWriter{limit: 100, err: writerErr}
	interp, _, stdoutReader, stderrReader, err = evaluateAntigravityWithWriter(t, stdout, []byte("stderr"), nil, tasksession.SessionExpectation{}, nil, 3, failing)
	if !errors.Is(err, writerErr) || interp.Verdict != "" {
		t.Fatalf("writer fault interpretation=%+v err=%v", interp, err)
	}
	if stdoutReader.Offset != len(stdout) || !stdoutReader.EOF || stderrReader.Offset != len("stderr") || !stderrReader.EOF {
		t.Fatalf("writer fault did not drain streams: stdout=%+v stderr=%+v", stdoutReader, stderrReader)
	}
}

func TestEvidenceReadErrorsRemainOperational(t *testing.T) {
	readErr := errors.New("stderr read failed")
	stdoutReader := &printfixture.Reader{Data: printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), ""), Chunk: 2}
	stderrReader := &errorReader{data: []byte("diagnostic"), err: readErr, chunk: 2}
	evidence := &testEvidence{readers: map[predicate.Stream]io.Reader{predicate.Stdout: stdoutReader, predicate.Stderr: stderrReader}}
	seal := validSeal(NewPrintInterpreter().Reference())
	var answer bytes.Buffer
	interp, err := NewPrintInterpreter().Evaluate(predicate.Input{Seal: seal}, evidence, &answer)
	if !errors.Is(err, readErr) || interp.Verdict != "" {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
}

func evaluateAntigravity(t *testing.T, stdout, stderr []byte, alter func(*exitrecord.ProviderExitRecord), expected tasksession.SessionExpectation, recorded *tasksession.SessionIdentity, chunk int) (taskinterpretation.Interpretation, []byte, *printfixture.Reader, *printfixture.Reader, error) {
	return evaluateAntigravityWithWriter(t, stdout, stderr, alter, expected, recorded, chunk, &bytes.Buffer{})
}

func evaluateAntigravityWithWriter(t *testing.T, stdout, stderr []byte, alter func(*exitrecord.ProviderExitRecord), expected tasksession.SessionExpectation, recorded *tasksession.SessionIdentity, chunk int, writer io.Writer) (taskinterpretation.Interpretation, []byte, *printfixture.Reader, *printfixture.Reader, error) {
	return evaluateInterpreterWithWriter(t, NewPrintInterpreter(), stdout, stderr, alter, expected, recorded, chunk, writer)
}

func evaluateInterpreter(t *testing.T, interpreter predicate.Interpreter, stdout, stderr []byte, alter func(*exitrecord.ProviderExitRecord), expected tasksession.SessionExpectation, recorded *tasksession.SessionIdentity, chunk int) (taskinterpretation.Interpretation, []byte, *printfixture.Reader, *printfixture.Reader, error) {
	return evaluateInterpreterWithWriter(t, interpreter, stdout, stderr, alter, expected, recorded, chunk, &bytes.Buffer{})
}

func evaluateInterpreterWithWriter(t *testing.T, interpreter predicate.Interpreter, stdout, stderr []byte, alter func(*exitrecord.ProviderExitRecord), expected tasksession.SessionExpectation, recorded *tasksession.SessionIdentity, chunk int, writer io.Writer) (taskinterpretation.Interpretation, []byte, *printfixture.Reader, *printfixture.Reader, error) {
	t.Helper()
	stdoutReader := &printfixture.Reader{Data: stdout, Chunk: chunk}
	stderrReader := &printfixture.Reader{Data: stderr, Chunk: chunk}
	evidence := &testEvidence{readers: map[predicate.Stream]io.Reader{predicate.Stdout: stdoutReader, predicate.Stderr: stderrReader}}
	seal := validSeal(interpreter.Reference())
	if alter != nil {
		alter(&seal)
	}
	if buffer, ok := writer.(*bytes.Buffer); ok {
		result, err := interpreter.Evaluate(predicate.Input{Seal: seal, ExpectedSession: expected, RecordedSession: recorded}, evidence, buffer)
		return result, buffer.Bytes(), stdoutReader, stderrReader, err
	}
	result, err := interpreter.Evaluate(predicate.Input{Seal: seal, ExpectedSession: expected, RecordedSession: recorded}, evidence, writer)
	return result, nil, stdoutReader, stderrReader, err
}

func validSeal(ref predicateref.PredicateRef) exitrecord.ProviderExitRecord {
	raw := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
	}
	manifest, err := controlrecord.MarshalCanonical(raw)
	if err != nil {
		panic(err)
	}
	return exitrecord.ProviderExitRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          printfixture.RootID,
		TaskID:          printfixture.TaskID,
		SpecSHA256:      printfixture.SpecSHA256,
		MetaSHA256:      printfixture.MetaSHA256,
		InvocationState: exitrecord.InvocationStarted,
		ExitCode:        0,
		Predicate:       ref,
		RawManifest:     raw,
		ManifestSHA256:  taskdigest.ComputeSHA256(manifest),
		ClosedAt:        "2026-09-13T00:00:00Z",
	}
}

func assertCounter(t *testing.T, name string, actual *int64, want int64) {
	t.Helper()
	if actual == nil || *actual != want {
		t.Fatalf("%s counter=%v want=%d", name, actual, want)
	}
}

type testEvidence struct {
	readers map[predicate.Stream]io.Reader
}

func (e *testEvidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	reader, ok := e.readers[stream]
	if !ok {
		return fmt.Errorf("missing %v evidence", stream)
	}
	return consume(reader)
}

type errorReader struct {
	data  []byte
	err   error
	chunk int
	off   int
}

func (r *errorReader) Read(p []byte) (int, error) {
	if r.off == len(r.data) {
		return 0, r.err
	}
	size := r.chunk
	if size <= 0 || size > len(p) {
		size = len(p)
	}
	if remaining := len(r.data) - r.off; size > remaining {
		size = remaining
	}
	copy(p[:size], r.data[r.off:r.off+size])
	r.off += size
	return size, nil
}

type boundedFailWriter struct {
	limit int
	wrote int
	err   error
}

func (w *boundedFailWriter) Write(data []byte) (int, error) {
	if w.wrote >= w.limit {
		return 0, w.err
	}
	n := w.limit - w.wrote
	if n > len(data) {
		n = len(data)
	}
	w.wrote += n
	if n < len(data) {
		return n, w.err
	}
	return n, nil
}

type trackingWriter struct {
	bytes.Buffer
	maxWrite int
}

func (w *trackingWriter) Write(data []byte) (int, error) {
	if len(data) > w.maxWrite {
		w.maxWrite = len(data)
	}
	return w.Buffer.Write(data)
}

// The live permission failure reported denied_actions beside a SUCCESS status.
// A partial answer must not turn this refusal-shaped envelope into completion.
func TestObservedDeniedActionWithPartialAnswerIsRejected(t *testing.T) {
	stdout := []byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000","status":"SUCCESS","response":"I started the task.","denied_actions":[{"action":"read_file","display_name":"ViewFile"}]}`)
	interp, _, reader, stderr, err := evaluateAntigravity(t, stdout, nil, nil, tasksession.SessionExpectation{}, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictRejected || interp.Session != nil {
		t.Fatalf("denied action was publishable: %+v", interp)
	}
	assertReadersDrained(t, reader, stderr, len(stdout), 0)
}
