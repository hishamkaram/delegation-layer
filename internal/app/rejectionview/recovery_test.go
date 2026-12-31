package rejectionview

import (
	"strings"
	"testing"

	sessionhuman "github.com/hishamkaram/delegation-layer/internal/app/runtimesession/human"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/macsession"

	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestRejectedRecoveryNativeLoginGuidance(t *testing.T) {
	available := false
	for _, test := range []struct {
		name        string
		diagnostics []outputdiagnostic.OutputDiagnostic
		failure     *failureview.Failure
		want        string
	}{
		{name: "validated", diagnostics: []outputdiagnostic.OutputDiagnostic{authdiagnostic.ProviderAuthenticationFailureDiagnostic()}, want: "run_native_provider_login"},
		{name: "code alone", diagnostics: []outputdiagnostic.OutputDiagnostic{{Code: "provider_authentication_failed", Message: "untrusted"}}, want: "stop_and_report"},
		{name: "operational", diagnostics: []outputdiagnostic.OutputDiagnostic{authdiagnostic.ProviderAuthenticationFailureDiagnostic()}, failure: &failureview.Failure{Code: "storage_failed", NextAction: "stop_and_report"}, want: "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := controlresponse.New("collect")
			response.Outcome = &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected, Predicate: predicateref.PredicateRef{Adapter: "claude:print"}, Diagnostics: test.diagnostics}
			response.Failure = test.failure
			Apply(&response, &available, macsession.StatusUnknown)
			if response.Failure == nil || response.Failure.NextAction != test.want {
				t.Fatalf("failure=%+v want %s", response.Failure, test.want)
			}
			if test.name == "operational" && response.Failure.Code != "storage_failed" {
				t.Fatal("operational failure replaced")
			}
		})
	}
}

// A recorded non-GUI provider session redirects only Claude authentication
// guidance; every other session state and failure keeps its existing action.
func TestRejectedRecoverySessionAwareGuidance(t *testing.T) {
	available := false
	auth := []outputdiagnostic.OutputDiagnostic{authdiagnostic.ProviderAuthenticationFailureDiagnostic()}
	for _, test := range []struct {
		name        string
		adapter     string
		diagnostics []outputdiagnostic.OutputDiagnostic
		failure     *failureview.Failure
		session     macsession.Status
		want        string
		reason      string
	}{
		{name: "claude auth non-gui", adapter: "claude:print", diagnostics: auth, session: macsession.StatusNonGUI, want: runtimesession.RestartInGUI, reason: runtimesession.NotGUI},
		{name: "claude auth gui", adapter: "claude:print", diagnostics: auth, session: macsession.StatusGUI, want: "run_native_provider_login"},
		{name: "claude auth unknown", adapter: "claude:print", diagnostics: auth, session: macsession.StatusUnknown, want: "run_native_provider_login"},
		{name: "codex auth non-gui", adapter: "codex:exec", diagnostics: []outputdiagnostic.OutputDiagnostic{authdiagnostic.ProviderSignInFailureDiagnostic()}, session: macsession.StatusNonGUI, want: "run_native_provider_login"},
		{name: "other provider non-gui", adapter: "opencode:run", diagnostics: auth, session: macsession.StatusNonGUI, want: "stop_and_report"},
		{name: "non-auth rejection non-gui", adapter: "claude:print", session: macsession.StatusNonGUI, want: "stop_and_report"},
		{name: "operational non-gui", adapter: "claude:print", diagnostics: auth, failure: &failureview.Failure{Code: "storage_failed", NextAction: "stop_and_report"}, session: macsession.StatusNonGUI, want: "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := controlresponse.New("collect")
			response.Outcome = &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected, Predicate: predicateref.PredicateRef{Adapter: test.adapter}, Diagnostics: test.diagnostics}
			response.Failure = test.failure
			Apply(&response, &available, test.session)
			if response.Failure == nil || response.Failure.NextAction != test.want || response.Failure.ReasonCode != test.reason {
				t.Fatalf("failure=%+v want %s/%q", response.Failure, test.want, test.reason)
			}
			var human strings.Builder
			sessionhuman.WriteRecoveryGuidance(&human, response.Failure)
			if (human.Len() != 0) != (test.reason != "") || (test.reason != "" && !strings.Contains(human.String(), "docs/cli-reference.md#macos-login-session")) {
				t.Fatalf("human guidance=%q", human.String())
			}
		})
	}
}
