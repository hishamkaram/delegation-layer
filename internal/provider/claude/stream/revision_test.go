package stream

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clidentityfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/identityfixture"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const (
	unsupportedReasonCanary = "sk-ant-canary-0000-secret"
)

func unsupportedCompletionLines(principal string) []string {
	return []string{interactiveInitLine(clcontract.WorkspaceWriteMode), principal}
}

func TestCurrentUnknownCompletionReasonIsUnsupported(t *testing.T) {
	principal := principalLine()
	stop := func(value string) string {
		return mutateLine(principal, `"stop_reason":"end_turn"`, `"stop_reason":`+value)
	}
	terminal := func(value string) string {
		return mutateLine(principal, `"terminal_reason":"completed"`, `"terminal_reason":`+value)
	}
	canary := `"` + unsupportedReasonCanary + `"`
	oversized := `"` + strings.Repeat("r", 129) + `"`
	for _, tc := range []struct {
		name, line, want, field string
	}{
		{"unknown stop_reason", stop(canary), refusalUnsupportedCompletion, "stop_reason"},
		{"empty stop_reason", stop(`""`), refusalUnsupportedCompletion, "stop_reason"},
		{"unknown terminal_reason", terminal(canary), refusalUnsupportedCompletion, "terminal_reason"},
		{"unknown stop and terminal", mutateLine(stop(canary), `"terminal_reason":"completed"`, `"terminal_reason":`+canary), refusalUnsupportedCompletion, "stop_reason"},
		{"documented max_tokens", stop(`"max_tokens"`), refusalIncomplete, ""},
		{"documented refusal", stop(`"refusal"`), refusalRefused, ""},
		{"documented interruption", stop(`"interrupted"`), refusalProviderFailed, ""},
		{"documented max_turns", terminal(`"max_turns"`), refusalProviderFailed + ": terminal_reason=max_turns", ""},
		{"stop_reason number", stop(`7`), refusalMalformed, ""},
		{"stop_reason oversized", stop(oversized), refusalMalformed, ""},
		{"terminal_reason null", terminal(`null`), refusalMalformed, ""},
		{"terminal_reason number", terminal(`1`), refusalMalformed, ""},
		{"terminal_reason oversized", terminal(oversized), refusalMalformed, ""},
		{"principal failure precedes unsupported terminal", mutateLine(mutateLine(terminal(canary), `"subtype":"success"`, `"subtype":"error_during_execution"`), `"is_error":false`, `"is_error":true`), refusalProviderFailed + ": error_during_execution", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interpretation, answer := evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), unsupportedCompletionLines(tc.line))
			requireUnsupportedVerdict(t, interpretation, answer, tc.want, tc.field)
			if frozen, _ := evaluateWriteTrace(t, newScopedInterpreter(clcontract.WorkspaceWriteMode), unsupportedCompletionLines(tc.line)); tc.want == refusalUnsupportedCompletion &&
				(frozen.Verdict != task.VerdictRejected || frozen.Refusal != refusalMalformed) {
				t.Fatalf("frozen scoped revision changed its unknown-reason class: %+v", frozen)
			}
		})
	}
	for name, line := range map[string]string{
		"missing reasons": mutateLine(mutateLine(principal, `"stop_reason":"end_turn",`, ""), `"terminal_reason":"completed",`, ""),
		"null stop":       stop(`null`),
	} {
		interpretation, answer := evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), unsupportedCompletionLines(line))
		requireCommittedPrincipal(t, name, interpretation, answer)
	}
}

// requireUnsupportedVerdict requires the exact refusal and, for an
// unsupported completion, a sanitized diagnostic that names only the field.
func requireUnsupportedVerdict(t *testing.T, interpretation taskinterpretation.Interpretation, answer, want, field string) {
	t.Helper()
	if interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != want || answer != "" {
		t.Fatalf("interpretation=%+v answer=%q want %q", interpretation, answer, want)
	}
	if err := taskinterpretation.ValidateInterpretation(interpretation); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(interpretation)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(unsupportedReasonCanary)) {
		t.Fatalf("provider reason leaked into the interpretation: %s", encoded)
	}
	if want != refusalUnsupportedCompletion {
		return
	}
	if len(interpretation.Diagnostics) == 0 || interpretation.Diagnostics[0].Code != "unsupported_completion" || interpretation.Diagnostics[0].Field != field {
		t.Fatalf("diagnostics=%+v want field %q", interpretation.Diagnostics, field)
	}
}

// TestCurrentUnsupportedFollowUpKeepsPrincipalPriority places unknown reasons
// after the principal result: they reject as unsupported unless the principal
// or an identity or syntax fault takes precedence.
func TestCurrentUnsupportedFollowUpKeepsPrincipalPriority(t *testing.T) {
	canary := `"` + unsupportedReasonCanary + `"`
	followUp := clstreamfixture.AttributedResultLine("neutral follow-up", clstreamfixture.NotificationAttribution(1), 1, "0.4982")
	unsupportedTerminal := withResultMetadata(clstreamfixture.TraceFirstFollowUp, followUp, `"terminal_reason":"completed"`, `"terminal_reason":`+canary)
	unsupportedStop := withResultMetadata(clstreamfixture.TraceFirstFollowUp, followUp, `"stop_reason":"end_turn"`, `"stop_reason":`+canary)
	principalStop := withResultMetadata(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 12, "0.4747"), `"stop_reason":"end_turn"`, `"stop_reason":`+canary)
	failedPrincipal := clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"`+clsessionfixture.UUID+`","errors":["failed"],"result_index":0}`)
	both := func(first, second func([]string) []string) func([]string) []string {
		return func(lines []string) []string { return second(first(lines)) }
	}
	// A complete native negative principal settles the interactive transport,
	// so interactive replay reports the same canonical class as print; a
	// malformed stream and an unready session remain incomplete.
	for _, tc := range []struct {
		name        string
		mutate      func([]string) []string
		expected    tasksession.SessionExpectation
		want, field string
		interactive string
	}{
		{"follow-up terminal", unsupportedTerminal, tasksession.SessionExpectation{}, refusalUnsupportedCompletion, "terminal_reason", refusalUnsupportedCompletion},
		{"follow-up stop", unsupportedStop, tasksession.SessionExpectation{}, refusalUnsupportedCompletion, "stop_reason", refusalUnsupportedCompletion},
		{"principal stop before follow-up terminal", both(principalStop, unsupportedTerminal), tasksession.SessionExpectation{}, refusalUnsupportedCompletion, "stop_reason", refusalUnsupportedCompletion},
		{"failed principal before follow-up terminal", both(failedPrincipal, unsupportedTerminal), tasksession.SessionExpectation{}, refusalProviderFailed + ": error_during_execution: failed", "", refusalProviderFailed + ": error_during_execution: failed"},
		{"identity before follow-up terminal", unsupportedTerminal, tasksession.SessionExpectation{Required: true, ID: "123e4567-e89b-12d3-a456-426614174001"}, refusalIdentity, "", refusalIncomplete},
		{"syntax before follow-up terminal", func(lines []string) []string { return append(unsupportedTerminal(lines), "{") }, tasksession.SessionExpectation{}, refusalMalformed, "", refusalIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expected := tc.expected
			if !expected.Required {
				expected = tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}
			}
			stdout := clstreamfixture.JSONL(tc.mutate(followUpTraceForMode(clcontract.WorkspaceWriteMode))...)
			interpretation, answer := evaluateExpected(t, NewWorkspaceWriteInterpreter(), stdout, expected)
			requireUnsupportedVerdict(t, interpretation, answer, tc.want, tc.field)
			interactive := []byte(strings.Join(wrapInteractiveSession(tc.mutate(followUpTraceForMode(clcontract.WorkspaceWriteMode))), "\n") + "\n")
			sealed, sealedAnswer := evaluateExpected(t, newInteractionInterpreter(clcontract.WorkspaceWriteMode), interactive, expected)
			requireUnsupportedVerdict(t, sealed, sealedAnswer, tc.interactive, tc.field)
		})
	}
}

func evaluateExpected(t *testing.T, v predicate.Interpreter, stdout []byte, expected tasksession.SessionExpectation) (taskinterpretation.Interpretation, string) {
	t.Helper()
	var answer bytes.Buffer
	input := predicate.Input{Seal: clevidence.Seal(stdout, v.Reference()), ExpectedSession: expected}
	interpretation, err := v.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	return interpretation, answer.String()
}

// TestCurrentRevisionsRecoverScopedSealsWithoutRewriting re-evaluates a
// sealed scoped trace that its own revision rejects only for opaque payload
// keys: the current revision publishes the principal answer, the original
// seal and evidence are unchanged, and the scoped revision stays replay-only.
func TestCurrentRevisionsRecoverScopedSealsWithoutRewriting(t *testing.T) {
	registry := clregistryfixture.New(t, Interpreters())
	opaque := `{"type":"assistant","session_id":"` + clsessionfixture.UUID + `","message":{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"x","input":{"a":1,"A":2}}]}}`
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		lines := []string{interactiveInitLine(mode), opaque, principalLine()}
		requireScopedSealRecovers(t, registry, clcontract.ScopedReference(mode), clcontract.ReferenceForMode(mode), lines)
		requireScopedSealRecovers(t, registry, clcontract.ScopedInteractionReference(mode), clcontract.AuthenticationInteractionReference(mode), wrapInteractiveSession(lines))
		// The current and the principal-only advisory revisions are no
		// source: the advisory one shares the current verdict rules.
		for _, reference := range []predicateref.PredicateRef{clcontract.ReferenceForMode(mode), clcontract.AdvisoryReference(mode)} {
			if _, err := registry.ResolveRecovery(reference); !errors.Is(err, predicate.ErrRecoveryUnsupported) {
				t.Fatalf("%s %s became a recovery source: %v", mode, reference.Version, err)
			}
		}
	}
}

// requireScopedSealRecovers requires source to reject lines on replay, its
// single recovery target to publish the principal answer without rewriting
// the seal or evidence, and source never to act as a recovery target.
func requireScopedSealRecovers(t *testing.T, registry predicate.Registry, source, target predicateref.PredicateRef, lines []string) {
	t.Helper()
	stdout := []byte(strings.Join(lines, "\n") + "\n")
	original := bytes.Clone(stdout)
	input := clevidence.Input(stdout, source)
	replay, err := registry.Resolve(source)
	if err != nil {
		t.Fatal(err)
	}
	if rejected, replayErr := replay.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, new(bytes.Buffer)); replayErr != nil || rejected.Verdict != task.VerdictRejected {
		t.Fatalf("%s replay=%+v err=%v", source.Version, rejected, replayErr)
	}
	recovery, err := registry.ResolveRecovery(source)
	if err != nil || !recovery.Target().Equal(target) {
		t.Fatalf("%s recovery=%v err=%v", source.Version, recovery, err)
	}
	var answer bytes.Buffer
	recovered, err := recovery.Recover(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	requireCommittedPrincipal(t, source.Version, recovered, answer.String())
	if !input.Seal.Predicate.Equal(source) || !bytes.Equal(stdout, original) {
		t.Fatal("recovery rewrote the sealed source predicate or evidence")
	}
	frozen, ok := replay.(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatalf("%s lost its recovery contract", source.Version)
	}
	if _, err = frozen.Recover(input, &clevidence.Evidence{Stdout: stdout}, new(bytes.Buffer)); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("%s scoped revision became a recovery target: %v", source.Version, err)
	}
}

// TestRecordIdentityObserverReadsTheAdvisoryProjection proves an opaque
// payload with repeated keys before init cannot hide the session identity,
// while an ambiguous session field still stops observation.
func TestRecordIdentityObserverReadsTheAdvisoryProjection(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer := clidentityfixture.New(t, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	hook := `{"type":"system","subtype":"hook_response","session_id":"` + clsessionfixture.UUID + `","output":{"a":1,"A":2}}`
	for _, line := range []string{hook, minimalInitLine(clcontract.WorkspaceWriteMode, `,"tools":[],"Tools":[]`)} {
		if err := clidentityfixture.Observe(observer, line); err != nil {
			t.Fatalf("observe %s: %v", line, err)
		}
	}
	ambiguous := mutateLine(clstreamfixture.WriteInitLine(clsessionfixture.UUID), `"cwd"`, `"Session_Id":"`+clsessionfixture.UUID+`","cwd"`)
	if err := clidentityfixture.Observe(observer, ambiguous); err == nil {
		t.Fatal("ambiguous session field was observed")
	}
	if err := observer.Complete(); err != nil || len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}) {
		t.Fatalf("identities=%+v err=%v", got, err)
	}
}

// TestObservedIdentityLeavesFrozenVerdictToItsPredicate pins the identity
// observer's boundary: its one advisory projection records the exact session
// once past an ambiguous opaque hook payload, and that recorded identity
// changes no verdict. Each sealed predicate still selects its own decoder, so
// the frozen scoped revisions reject the same stream and the current
// revisions publish the principal answer.
func TestObservedIdentityLeavesFrozenVerdictToItsPredicate(t *testing.T) {
	hook := `{"type":"system","subtype":"hook_response","session_id":"` + clsessionfixture.UUID + `","output":{"a":1,"A":2}}`
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		lines := []string{hook, interactiveInitLine(mode), principalLine()}
		recorded := requireObservedIdentityOnce(t, lines)
		for _, revision := range []struct {
			v      predicate.Interpreter
			trace  []string
			frozen bool
		}{
			{newScopedInterpreter(mode), lines, true},
			{newScopedInteractionInterpreter(mode), wrapInteractiveSession(lines), true},
			{NewInterpreter(mode), lines, false},
			{newInteractionInterpreter(mode), wrapInteractiveSession(lines), false},
		} {
			stdout := []byte(strings.Join(revision.trace, "\n") + "\n")
			input := clevidence.Input(stdout, revision.v.Reference())
			input.RecordedSession = &recorded
			var answer bytes.Buffer
			interpretation, err := revision.v.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
			if err != nil {
				t.Fatal(err)
			}
			label := mode + " " + revision.v.Reference().Version
			if !revision.frozen {
				requireCommittedPrincipal(t, label, interpretation, answer.String())
			} else if interpretation.Verdict != task.VerdictRejected || answer.Len() != 0 {
				t.Fatalf("%s accepted the opaque hook after identity was observed: %+v", label, interpretation)
			}
		}
	}
}

// requireObservedIdentityOnce feeds lines to the one record identity
// observer and requires it to record the exact expected session once.
func requireObservedIdentityOnce(t *testing.T, lines []string) tasksession.SessionIdentity {
	t.Helper()
	var got []tasksession.SessionIdentity
	observer := clidentityfixture.New(t, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	for _, line := range lines {
		if err := clidentityfixture.Observe(observer, line); err != nil {
			t.Fatalf("observe: %v", err)
		}
	}
	want := tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}
	if err := observer.Complete(); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("identities=%+v err=%v", got, err)
	}
	return got[0]
}
