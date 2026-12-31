package rejectionview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
)

const (
	claudePrint = "claude:print"
	codexExec   = "codex:exec"
)

// refusedLogin returns the provider whose own evidence says that it could not
// sign in. Only these providers report that evidence.
func refusedLogin(outcome *taskoutcome.OutcomeRecord) (string, bool) {
	if outcome == nil || outcome.Verdict != task.VerdictRejected || !authdiagnostic.HasProviderAuthenticationFailure(outcome.Diagnostics) {
		return "", false
	}
	adapter := outcome.Predicate.Adapter
	return adapter, adapter == claudePrint || adapter == codexExec
}

// Apply selects collect's recovery guidance for a rejected
// outcome. providerSession is the recorded session of the provider that ran the
// turn; only a recorded non-GUI session changes Claude authentication guidance.
func Apply(response *controlresponse.Envelope, available *bool, providerSession macsession.Status) {
	if available == nil {
		return
	}
	// The lifecycle owner proved an exact-session handoff after output-silence
	// termination. Keep that guidance alongside the rejected outcome and exit 4.
	if response.Status == string(resumption.ContinuationIdleTimedOut) && response.Continuation != nil && response.Continuation.Resumable {
		return
	}
	if response.Failure != nil && response.Failure.Code != "provider_output_rejected" {
		return
	}
	failure := failureview.Failure{Code: "provider_output_rejected", Stage: "collect", NextAction: "stop_and_report"}
	if *available {
		failure.NextAction = "recheck"
	}
	if adapter, refused := refusedLogin(response.Outcome); refused {
		failure.NextAction = "run_native_provider_login"
		if adapter == claudePrint && providerSession == macsession.StatusNonGUI {
			// The session is context, not the proven cause: logging in again
			// cannot help while the runtime cannot reach the login Keychain.
			failure.NextAction = runtimesession.RestartInGUI
			failure.ReasonCode = runtimesession.NotGUI
		}
	}
	response.Failure = &failure
}
