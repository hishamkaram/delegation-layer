package printstream

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/fixture"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// This is the non-secret envelope observed from the actual supervised 1.2.2
// invocation on 2026-09-14. Authentication failed before a conversation existed.
func TestObservedAuthenticationFailureCannotPublish(t *testing.T) {
	stdout := []byte(`{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out","duration_seconds":0,"num_turns":0,"usage":{"input_tokens":0,"output_tokens":0,"thinking_tokens":0,"cache_read_tokens":0,"total_tokens":0}}`)
	stderr := []byte("Error: authentication required. Run 'agy' to log in, then retry.\nerror: authentication failed or timed out\n")
	interpretation, answer, stdoutReader, stderrReader, err := evaluateInterpreter(t, NewCurrentPrintInterpreter(), stdout, stderr, func(seal *exitrecord.ProviderExitRecord) {
		seal.ExitCode = 1
	}, tasksession.SessionExpectation{}, nil, 1)
	if err != nil || interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != refusalAuthenticationUnavailable || interpretation.Session != nil || len(answer) != 0 {
		t.Fatalf("authentication failure interpretation=%+v answer=%q err=%v", interpretation, answer, err)
	}
	if strings.Contains(interpretation.Refusal, printcontract.AuthenticationErrorText) {
		t.Fatalf("raw authentication error was published: %+v", interpretation)
	}
	if len(interpretation.Usage) != 1 || interpretation.Usage[0].Reliability != taskusage.UsageReliabilityUnreliable {
		t.Fatalf("authentication failure usage is not marked unreliable: %+v", interpretation.Usage)
	}
	assertReadersDrained(t, stdoutReader, stderrReader, len(stdout), len(stderr))
}

func TestErrorRevisionPreservesHistoricalAndCurrentRules(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		legacy     string
		historical string
		current    string
	}{
		{"authentication", `{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out"}`, refusalIdentityMismatch, "provider-failed: status=ERROR: authentication failed or timed out", refusalAuthenticationUnavailable},
		{"success needs UUID", `{"conversation_id":"","status":"SUCCESS","response":"answer"}`, refusalIdentityMismatch, refusalIdentityMismatch, refusalIdentityMismatch},
		{"unknown status", `{"conversation_id":"","status":"OTHER","response":""}`, refusalInvalidOutput, refusalInvalidOutput, refusalInvalidOutput},
		{"duplicate status", `{"conversation_id":"","status":"ERROR","status":"ERROR","response":""}`, refusalInvalidOutput, refusalInvalidOutput, refusalInvalidOutput},
		{"wrong identity type", `{"conversation_id":null,"status":"ERROR","response":""}`, refusalInvalidOutput, refusalInvalidOutput, refusalInvalidOutput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interpreters := []struct {
				name  string
				value predicate.Interpreter
				want  string
			}{
				{name: "legacy", value: NewPrintInterpreter(), want: tc.legacy},
				{name: "historical-current", value: NewHistoricalCurrentPrintInterpreterForMode(config.ModeWorkspaceWrite), want: tc.historical},
				{name: "current", value: NewCurrentPrintInterpreter(), want: tc.current},
			}
			for _, candidate := range interpreters {
				t.Run(candidate.name, func(t *testing.T) {
					stdout := &printfixture.Reader{Data: []byte(tc.body), Chunk: 1}
					stderr := &printfixture.Reader{Data: []byte("diagnostic"), Chunk: 1}
					evidence := &testEvidence{readers: map[predicate.Stream]io.Reader{predicate.Stdout: stdout, predicate.Stderr: stderr}}
					var answer bytes.Buffer
					result, err := candidate.value.Evaluate(predicate.Input{Seal: validSeal(candidate.value.Reference())}, evidence, &answer)
					if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != candidate.want || result.Session != nil {
						t.Fatalf("result=%+v err=%v want refusal=%s", result, err, candidate.want)
					}
					assertReadersDrained(t, stdout, stderr, len(tc.body), len("diagnostic"))
				})
			}
		})
	}

	legacy := NewPrintInterpreter().Reference()
	historical := NewHistoricalCurrentPrintInterpreterForMode(config.ModeWorkspaceWrite).Reference()
	current := NewCurrentPrintInterpreter().Reference()
	if legacy.Equal(historical) || historical.Equal(current) || legacy.Equal(current) || historical.Version != "1.2.2-auth2" || current.Version != "1.2.2-auth3" || !strings.HasSuffix(printcontract.CurrentPrintContract, "\n") || !strings.HasSuffix(printcontract.CurrentAuthPrintContract, "\n") {
		t.Fatalf("revisions not distinct: legacy=%+v historical=%+v current=%+v", legacy, historical, current)
	}
}

func TestCurrentAuthenticationClassificationRequiresExactEnvelope(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		stderr   string
		want     string
		contains string
	}{
		{name: "similar error text", body: `{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed"}`, want: "provider-failed: status=ERROR: authentication failed", contains: "authentication failed"},
		{name: "success status", body: `{"conversation_id":"","status":"SUCCESS","response":"","error":"authentication failed or timed out"}`, want: refusalIdentityMismatch},
		{name: "nonempty response", body: `{"conversation_id":"","status":"ERROR","response":"answer","error":"authentication failed or timed out"}`, want: "provider-failed: status=ERROR: authentication failed or timed out", contains: "authentication failed or timed out"},
		{name: "whitespace response", body: `{"conversation_id":"","status":"ERROR","response":" ","error":"authentication failed or timed out"}`, want: "provider-failed: status=ERROR: authentication failed or timed out", contains: "authentication failed or timed out"},
		{name: "nonempty conversation", body: `{"conversation_id":"` + agyfixture.Conversation + `","status":"ERROR","response":"","error":"authentication failed or timed out"}`, want: "provider-failed: status=ERROR: authentication failed or timed out", contains: "authentication failed or timed out"},
		{name: "stderr only", body: `{"conversation_id":"","status":"ERROR","response":""}`, stderr: printcontract.AuthenticationErrorText, want: "provider-failed: status=ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, _, stdout, stderr, err := evaluateInterpreter(t, NewCurrentPrintInterpreter(), []byte(tc.body), []byte(tc.stderr), nil, tasksession.SessionExpectation{}, nil, 1)
			if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != tc.want || result.Session != nil {
				t.Fatalf("result=%+v err=%v want=%q", result, err, tc.want)
			}
			if tc.contains != "" && !strings.Contains(result.Refusal, tc.contains) {
				t.Fatalf("refusal=%q lost expected provider failure context", result.Refusal)
			}
			assertReadersDrained(t, stdout, stderr, len(tc.body), len(tc.stderr))
		})
	}
}
