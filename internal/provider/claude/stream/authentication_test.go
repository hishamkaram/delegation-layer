package stream

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	clselection "github.com/hishamkaram/delegation-layer/internal/provider/claude/selection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func authenticationAssistant(scope string) string {
	return fmt.Sprintf(`{"type":"assistant","session_id":%q,"parent_tool_use_id":%s,"error":"authentication_failed","message":{"role":"assistant","content":[{"type":"text","text":"private auth text"}]}}`, clsessionfixture.UUID, scope)
}

func TestAuthenticationDiagnosisRequiresStructuredRootFailure(t *testing.T) {
	for name, assistant := range map[string]string{"root": authenticationAssistant("null"), "nested": authenticationAssistant(`"tool-1"`), "unknown": mutateLine(authenticationAssistant("null"), `"authentication_failed"`, `"unknown"`), "text only": interactiveAssistant("authentication_failed")} {
		t.Run(name, func(t *testing.T) {
			got, answer := evaluateQuotaTrace(t, NewWorkspaceWriteInterpreter(), []string{clstreamfixture.WriteInitLine(clsessionfixture.UUID), assistant, apiErrorResult(`,"result_index":0`)}, 1)
			if got.Verdict != task.VerdictRejected || answer != "" {
				t.Fatalf("failure published: %+v", got)
			}
			want := "provider_failed"
			if name == "root" {
				want = "provider_authentication_failed"
			}
			if len(got.Diagnostics) == 0 || got.Diagnostics[0].Code != want {
				t.Fatalf("diagnostics=%+v want %s", got.Diagnostics, want)
			}
		})
	}
}

func TestAuthenticationDiagnosisKeepsUnvalidatedEvidenceGeneric(t *testing.T) {
	initial := clstreamfixture.WriteInitLine(clsessionfixture.UUID)
	assistant := authenticationAssistant("null")
	failed := apiErrorResult(`,"result_index":0`)
	for name, lines := range map[string][]string{
		"foreign session":      {initial, mutateLine(assistant, clsessionfixture.UUID, "11111111-1111-4111-8111-111111111111"), failed},
		"before init":          {assistant, initial, failed},
		"ambiguous error":      {initial, mutateLine(assistant, `"error":"authentication_failed"`, `"error":"authentication_failed","ERROR":"authentication_failed"`), failed},
		"successful result":    {initial, assistant, clstreamfixture.AttributedResultLine("answer", `,"result_index":0`, 1, "0.1")},
		"other failure":        {initial, assistant, mutateLine(failed, `"terminal_reason":"api_error"`, `"terminal_reason":"max_turns"`)},
		"consumed correlation": {initial, assistant, clstreamfixture.AttributedResultLine("answer", `,"result_index":0`, 1, "0.1"), apiErrorResult(clstreamfixture.NotificationAttribution(1))},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := evaluateQuotaTrace(t, NewWorkspaceWriteInterpreter(), lines, 1)
			if authdiagnostic.HasProviderAuthenticationFailure(got.Diagnostics) {
				t.Fatalf("unvalidated auth diagnosis: %+v", got)
			}
		})
	}
}

func TestAuthenticationDiagnosisRetainsPriorPolicyAndUsageWarning(t *testing.T) {
	lines := []string{clstreamfixture.WriteInitLine(clsessionfixture.UUID), authenticationAssistant("null"), mutateLine(apiErrorResult(`,"result_index":0`), `"usage":{`, `"usage":{"input_tokens":"invalid",`)}
	// A malformed but present usage counter is advisory even on rejected output.
	for _, v := range []predicate.Interpreter{NewWorkspaceWriteInterpreter(), newFollowUpInterpreter(clcontract.WorkspaceWriteMode)} {
		got, _ := evaluateQuotaTrace(t, v, lines, 1)
		wantAuth := v.Reference().Equal(clcontract.WorkspaceWriteReference())
		if authdiagnostic.HasProviderAuthenticationFailure(got.Diagnostics) != wantAuth {
			t.Fatalf("revision classification=%+v diagnostics=%+v", v.Reference(), got.Diagnostics)
		}
		warning := false
		for _, d := range got.Diagnostics {
			warning = warning || d.Code == "optional_usage_unavailable"
		}
		if !warning {
			t.Fatalf("present unreliable usage warning lost: %+v", got.Diagnostics)
		}
	}
}

func TestAuthenticationDiagnosisInteractiveAndOperationalPrecedence(t *testing.T) {
	lines := []string{clstreamfixture.WriteInitLine(clsessionfixture.UUID), authenticationAssistant("null"), apiErrorResult(`,"result_index":0`)}
	got, _ := evaluateInteractiveTrace(t, newInteractionInterpreter(clcontract.WorkspaceWriteMode), wrapInteractiveSession(lines))
	if !authdiagnostic.HasProviderAuthenticationFailure(got.Diagnostics) {
		t.Fatalf("interactive auth=%+v", got)
	}
	frozen, _ := evaluateInteractiveTrace(t, newFollowUpInteractionInterpreter(clcontract.WorkspaceWriteMode), wrapInteractiveSession(lines))
	if authdiagnostic.HasProviderAuthenticationFailure(frozen.Diagnostics) {
		t.Fatalf("frozen revision changed: %+v", frozen)
	}
	stdout := clstreamfixture.JSONL(lines...)
	v := NewWorkspaceWriteInterpreter()
	input := predicate.Input{Seal: clevidence.Seal(stdout, v.Reference()), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	input.Seal.Error = "capture failed"
	var answer bytes.Buffer
	got, err := v.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	if authdiagnostic.HasProviderAuthenticationFailure(got.Diagnostics) {
		t.Fatalf("capture fault mislabeled: %+v", got)
	}
}

func TestAuthenticationRevisionKeepsRetainedReferences(t *testing.T) {
	registry := clregistryfixture.New(t, Interpreters())
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		current := clcontract.ReferenceForMode(mode)
		wantVersion := "native-permissions-v7"
		if mode == clcontract.WorkspaceWriteMode {
			wantVersion = "native-permissions-v8"
		}
		if current.Version != wantVersion || clcontract.InteractionReference(mode).Version != "interactive-v9" {
			t.Fatalf("fresh revisions=%+v %+v", current, clcontract.InteractionReference(mode))
		}
		for _, ref := range []predicateref.PredicateRef{clcontract.FollowUpReference(mode), clcontract.FollowUpInteractionReference(mode), clcontract.AuthenticationInteractionReference(mode)} {
			requireRetainedAuthenticationReference(t, registry, ref)
		}
		if !strings.Contains(clcontract.ContractForMode(mode), clcontract.AuthenticationPolicy) || !strings.Contains(clcontract.GuidanceInteractionContract(), clcontract.AuthenticationPolicy) {
			t.Fatal("fresh contract omits auth policy")
		}
	}
}

func requireRetainedAuthenticationReference(t *testing.T, registry predicate.Registry, ref predicateref.PredicateRef) {
	t.Helper()
	resolved, err := registry.Resolve(ref)
	if err != nil || !resolved.Reference().Equal(ref) {
		t.Fatalf("retained reference missing: %+v %v", ref, err)
	}
	request := taskspec.TaskRecord{Mode: ref.Mode}
	request.RequestedConfig.Interactive = strings.HasPrefix(ref.Version, "interactive-")
	options, err := clselection.Normalize(request, clselection.Options{PredicateReference: ref})
	if err != nil || !options.PredicateReference.Equal(ref) || options.PermissionMode != clargs.NativeDefaultPermission(ref.Mode) {
		t.Fatalf("retained reconstruction failed: %+v %v", options, err)
	}
	if _, err := registry.ResolveRecovery(ref); !errors.Is(err, predicate.ErrRecoveryUnsupported) {
		t.Fatalf("diagnostic-only revision became recovery source: %v", err)
	}
}
