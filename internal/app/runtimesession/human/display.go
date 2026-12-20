package human

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"
)

const restartRuntimeGuidance = "The provider ran outside this user's GUI login session, where the login Keychain may be unavailable; logging in again may not help. Restart the runtime from the GUI login session: see docs/cli-reference.md#macos-login-session."

// WriteRecoveryGuidance prints the session-aware recovery advice, which
// human output otherwise conveys only through the provider's login diagnostic.
func WriteRecoveryGuidance(output *strings.Builder, failure *failureview.Failure) {
	if failure == nil || failure.ReasonCode != runtimesession.NotGUI {
		return
	}
	fmt.Fprintf(output, "guidance next_action=%s reason_code=%s message=%s\n", failure.NextAction, failure.ReasonCode, restartRuntimeGuidance)
}

func WriteHuman(output *strings.Builder, session *runtimesession.Response) {
	if session == nil {
		return
	}
	fmt.Fprintf(output, "runtime_session=%s\n", session.Status)
	for _, warning := range session.Warnings {
		fmt.Fprintf(output, "runtime_session_warning code=%s reason_code=%s message=%s\n", warning.Code, warning.ReasonCode, warning.Message)
	}
}
