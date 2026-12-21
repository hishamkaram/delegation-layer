package rejectionview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
)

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
	if response.Outcome != nil && response.Outcome.Verdict == task.VerdictRejected && response.Outcome.Predicate.Adapter == "claude:print" && authdiagnostic.HasProviderAuthenticationFailure(response.Outcome.Diagnostics) {
		failure.NextAction = "run_native_provider_login"
		if providerSession == macsession.StatusNonGUI {
			// The session is context, not the proven cause: logging in again
			// cannot help while the runtime cannot reach the login Keychain.
			failure.NextAction = runtimesession.RestartInGUI
			failure.ReasonCode = runtimesession.NotGUI
		}
	}
	response.Failure = &failure
}
