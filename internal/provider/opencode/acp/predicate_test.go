package acp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// extendLines returns a new slice; shared fixture lines are never mutated.
func extendLines(base []string, extra ...string) []string {
	return append(append([]string(nil), base...), extra...)
}

func acpSeal(stdout []byte, mode string) exitrecord.ProviderExitRecord {
	seal := ocfixture.ValidSeal(stdout, mode)
	seal.Predicate = ReferenceForMode(mode)
	return seal
}

// evaluateACP interprets stdout as sealed evidence of exchange.
func evaluateACP(t *testing.T, exchange acpExchange, stdout []byte, out io.Writer) taskinterpretation.Interpretation {
	t.Helper()
	result, err := NewInterpreter(exchange.mode).Evaluate(acpInput(exchange, stdout), &ocfixture.Evidence{Stdout: stdout}, out)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func acpInput(exchange acpExchange, stdout []byte) predicate.Input {
	input := predicate.Input{Seal: acpSeal(stdout, exchange.mode), RequestedConfig: exchange.config()}
	if exchange.expected != "" {
		input.ExpectedSession = tasksession.SessionExpectation{Required: true, ID: exchange.expected}
	}
	return input
}

func TestACPInterpreterCommitsOrderedRootAnswerOnly(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly, model: "opencode/big-pickle", effort: "high"}
	stdout := acpStdout(exchange.stream("end_turn",
		acpThought(acpRootSession), acpRootChunk(acpRootSession, "ROOT-"), acpChildChunk(acpRootSession, "CHILD"),
		acpRootChunk(acpRootSession, "SUM\n"), acpUpdate(acpRootSession, `{"sessionUpdate":"usage_update","used":1,"size":2}`),
	))
	var answer bytes.Buffer
	result := evaluateACP(t, exchange, stdout, &answer)
	if result.Verdict != task.VerdictCommitted || answer.String() != "ROOT-SUM\n" {
		t.Fatalf("verdict=%q refusal=%q answer=%q", result.Verdict, result.Refusal, answer.String())
	}
	if result.Session == nil || *result.Session != (tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: acpRootSession}) {
		t.Fatalf("session=%+v", result.Session)
	}
	if len(result.Usage) != 1 || result.Usage[0].Scope != taskusage.UsageScopeUnknown || result.Usage[0].Reliability != taskusage.UsageReliabilityReported {
		t.Fatalf("usage=%+v", result.Usage)
	}
	usage := result.Usage[0]
	ocfixture.AssertInt(t, "input", usage.InputTokens, 13083)
	ocfixture.AssertInt(t, "thinking", usage.ThinkingTokens, 35)
	ocfixture.AssertInt(t, "cache read", usage.CacheReadTokens, 15616)
	if usage.CacheCreationTokens != nil || taskusage.ValidateUsageMetadata(&usage) != nil {
		t.Fatalf("absent counter was synthesized or usage is invalid: %+v", usage)
	}
}

// TestACPInterpreterReplaysTheLiveVerdict feeds the same stream to the live
// protocol and to the sealed-evidence interpreter: both reach one verdict.
func TestACPInterpreterReplaysTheLiveVerdict(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeWorkspaceWrite, expected: ocfixture.Session}
	streams := map[string][]string{
		"success":      exchange.stream("end_turn", acpPermissionRequest("0", ocfixture.Session, "allow_once", "reject_once"), acpRootChunk(ocfixture.Session, "DONE")),
		"refusal":      exchange.stream("refusal", acpRootChunk(ocfixture.Session, "no")),
		"trailing":     append(exchange.stream("end_turn", acpRootChunk(ocfixture.Session, "DONE")), acpRootChunk(ocfixture.Session, "late")),
		"partial EOF":  exchange.stream("end_turn")[:4],
		"unknown kind": exchange.stream("end_turn", acpUpdate(ocfixture.Session, `{"sessionUpdate":"novel"}`), acpRootChunk(ocfixture.Session, "ok")),
	}
	for name, lines := range streams {
		t.Run(name, func(t *testing.T) {
			driver := newACPDriver(t, exchange, nil)
			driver.start(acpTestBrief)
			feedErr := driver.feed(lines...)
			result := evaluateACP(t, exchange, acpStdout(lines), io.Discard)
			live := feedErr == nil && driver.protocol.Complete() == nil && driver.protocol.session.answer.nonblank
			if live != (result.Verdict == task.VerdictCommitted) || (feedErr != nil) != (result.Refusal == outputcheck.Malformed) {
				t.Fatalf("live feed=%v complete=%v but replay verdict=%q refusal=%q", feedErr, driver.protocol.Complete(), result.Verdict, result.Refusal)
			}
		})
	}
}

func TestACPInterpreterRejectsEveryIncompleteOrFailedTurn(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	lines, promptID := exchange.setup()
	cases := map[string]struct {
		lines   []string
		refusal string
	}{
		"partial EOF with text":   {extendLines(lines, acpRootChunk(acpRootSession, "looks done")), outputcheck.Incomplete},
		"no output":               {nil, outputcheck.Incomplete},
		"max tokens":              {exchange.stream("max_tokens", acpRootChunk(acpRootSession, "cut")), outputcheck.ProviderFailed + ": stop_reason=max_tokens"},
		"cancelled":               {exchange.stream("cancelled", acpRootChunk(acpRootSession, "cut")), outputcheck.ProviderFailed + ": stop_reason=cancelled"},
		"native error":            {extendLines(lines, acpErrorResult(promptID, -32603, "secret upstream detail")), outputcheck.ProviderFailed + ": native_error"},
		"unacknowledged":          {extendLines(lines[:3], acpConfigResult(3, "mode=build")), outputcheck.ProviderFailed + ": configuration_unacknowledged"},
		"child-only answer":       {exchange.stream("end_turn", acpChildChunk(acpRootSession, "child answer")), outputcheck.Empty},
		"blank answer":            {exchange.stream("end_turn", acpRootChunk(acpRootSession, " \n\t")), outputcheck.Empty},
		"no answer":               {exchange.stream("end_turn"), outputcheck.Empty},
		"malformed record":        {extendLines(lines, `{"jsonrpc":"2.0"`), outputcheck.Malformed},
		"trailing request":        {extendLines(exchange.stream("end_turn", acpRootChunk(acpRootSession, "ok")), acpPermissionRequest("1", acpRootSession, "reject_once")), outputcheck.Malformed},
		"session mismatch":        {exchange.stream("end_turn", acpRootChunk("ses_other000000000000000000000", "x")), outputcheck.Identity},
		"wrong response ordering": {extendLines(lines[:1], acpConfigResult(2, "mode=plan")), outputcheck.Malformed},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			var answer bytes.Buffer
			result := evaluateACP(t, exchange, acpStdout(testCase.lines), &answer)
			if result.Verdict != task.VerdictRejected || result.Refusal != testCase.refusal || answer.Len() != 0 {
				t.Fatalf("verdict=%q refusal=%q answer=%d bytes, want rejected %q", result.Verdict, result.Refusal, answer.Len(), testCase.refusal)
			}
			if len(result.Diagnostics) == 0 || strings.Contains(result.Diagnostics[0].Message, "secret") || strings.Contains(result.Refusal, "secret") {
				t.Fatalf("diagnostics=%+v", result.Diagnostics)
			}
		})
	}
}

func TestACPInterpreterAppliesSealAndIdentityChecks(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeWorkspaceWrite, expected: ocfixture.Session}
	stdout := acpStdout(exchange.stream("end_turn", acpRootChunk(ocfixture.Session, "DONE")))
	mutate := map[string]func(*predicate.Input){
		"nonzero exit": func(input *predicate.Input) { input.Seal.ExitCode = 1 },
		"seal error":   func(input *predicate.Input) { input.Seal.Error = "native protocol did not complete" },
		"recorded session": func(input *predicate.Input) {
			input.RecordedSession = &tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: acpRootSession}
		},
		"fresh expected": func(input *predicate.Input) { input.ExpectedSession = tasksession.SessionExpectation{} },
	}
	for name, change := range mutate {
		t.Run(name, func(t *testing.T) {
			input := acpInput(exchange, stdout)
			change(&input)
			var answer bytes.Buffer
			result, err := NewInterpreter(exchange.mode).Evaluate(input, &ocfixture.Evidence{Stdout: stdout}, &answer)
			if err != nil {
				t.Fatal(err)
			}
			if result.Verdict != task.VerdictRejected || answer.Len() != 0 {
				t.Fatalf("verdict=%q refusal=%q answer=%d", result.Verdict, result.Refusal, answer.Len())
			}
		})
	}
	input := acpInput(exchange, stdout)
	input.Seal.Predicate = runcontract.ReferenceForMode(exchange.mode)
	if _, err := NewInterpreter(exchange.mode).Evaluate(input, &ocfixture.Evidence{Stdout: stdout}, io.Discard); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("run-sealed evidence under the ACP interpreter error=%v", err)
	}
	input = acpInput(exchange, stdout)
	input.RequestedConfig.Permission = opconfig.ModeReadOnly
	if _, err := NewInterpreter(exchange.mode).Evaluate(input, &ocfixture.Evidence{Stdout: stdout}, io.Discard); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("request context for another mode error=%v", err)
	}
}

func TestACPInterpreterKeepsOperationalFaultsSeparate(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	stdout := acpStdout(exchange.stream("end_turn", acpRootChunk(acpRootSession, "DONE")))
	writeErr := errors.New("payload writer failed")
	if _, err := NewInterpreter(exchange.mode).Evaluate(acpInput(exchange, stdout), &ocfixture.Evidence{Stdout: stdout}, &ocfixture.FailingWriter{Err: writeErr}); !errors.Is(err, writeErr) {
		t.Fatalf("answer writer failure error=%v", err)
	}
	readErr := errors.New("evidence read failed")
	if _, err := NewInterpreter(exchange.mode).Evaluate(acpInput(exchange, stdout), &ocfixture.Evidence{StdoutReader: &ocfixture.ErrorReader{Data: stdout[:40], Err: readErr}}, io.Discard); !errors.Is(err, readErr) {
		t.Fatalf("evidence read failure error=%v", err)
	}
}

func TestACPInterpreterIgnoresMalformedOptionalUsage(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	lines, promptID := exchange.setup()
	terminal := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn","usage":null}}`, promptID)
	result := evaluateACP(t, exchange, acpStdout(extendLines(lines, acpRootChunk(acpRootSession, "DONE"), terminal)), io.Discard)
	if result.Verdict != task.VerdictCommitted || len(result.Usage) != 0 || len(result.Diagnostics) != 0 {
		t.Fatalf("null usage is absent accounting: verdict=%q usage=%+v diagnostics=%+v", result.Verdict, result.Usage, result.Diagnostics)
	}
	for name, usage := range map[string]string{"negative": `{"inputTokens":-1}`, "string": `{"outputTokens":"many"}`, "array": `[]`} {
		t.Run(name, func(t *testing.T) {
			terminal := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn","usage":%s}}`, promptID, usage)
			stdout := acpStdout(append(append([]string(nil), lines...), acpRootChunk(acpRootSession, "DONE"), terminal))
			var answer bytes.Buffer
			result := evaluateACP(t, exchange, stdout, &answer)
			if result.Verdict != task.VerdictCommitted || answer.String() != "DONE" || len(result.Usage) != 0 || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "optional_usage_unavailable" {
				t.Fatalf("verdict=%q usage=%+v diagnostics=%+v", result.Verdict, result.Usage, result.Diagnostics)
			}
		})
	}
}

func TestACPInterpreterStreamsLargeAnswerWithoutLineLimit(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	text := strings.Repeat("a", 2*1024*1024)
	stdout := acpStdout(exchange.stream("end_turn", acpRootChunk(acpRootSession, text), acpRootChunk(acpRootSession, text)))
	sink := &ocfixture.CountingWriter{}
	result := evaluateACP(t, exchange, stdout, sink)
	if result.Verdict != task.VerdictCommitted || sink.Count != 2*len(text) || sink.Max > 64*1024 {
		t.Fatalf("verdict=%q streamed=%d (largest write %d) want %d in bounded chunks", result.Verdict, sink.Count, sink.Max, 2*len(text))
	}
}
