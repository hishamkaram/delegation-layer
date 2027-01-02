package supervisorfailure

import (
	"errors"
	"strings"

	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

// StartInProgress is the fact alone. A command that may not be repeated adds
// its own next step instead of the advice in Detail.
const StartInProgress = "Another command is still starting the supervisor for this state root."

type supervisorPublicError struct {
	message string
	cause   error
}

func (e *supervisorPublicError) Error() string { return e.message }

func (e *supervisorPublicError) Unwrap() error { return e.cause }

// Fixed preserves a sanitized message when this path must not add recovery guidance.
func Fixed(message string, cause error) error {
	return &supervisorPublicError{message: message, cause: cause}
}

// Root presents a state root that could not be opened. A refused root is
// reported with its own cause; any other fault keeps the command's message.
func Root(message string, err error) error {
	if refused := rootrefusal.Of(err); refused != nil {
		return refused
	}
	return Public(message, err)
}

// ReasonCode is the public reason of a failed supervisor command. A refused
// entry has its own reason here only: processes that serve the supervisor
// exchange a closed set of reasons, which does not include it.
func ReasonCode(err error) string {
	if refused := entryrefusal.Of(err); refused != nil {
		return refused.ReasonCode
	}
	return supervisordiagnostic.FailureReason(err)
}

func Public(message string, err error) error {
	detail := Detail(supervisordiagnostic.FailureReason(err))
	if refused := entryrefusal.Of(err); refused != nil {
		detail = refused.Error()
	}
	return &supervisorPublicError{message: explained(message, detail), cause: err}
}

// AfterDiagnostic presents a failure whose later diagnostic failed too. An
// entry that either of them refuses is named even beside the other failure,
// because supervisor commands fail until the entry is corrected.
func AfterDiagnostic(message string, failure, diagnosticErr error) error {
	err := errors.Join(failure, diagnosticErr)
	for _, cause := range []error{diagnosticErr, failure} {
		if refused := entryrefusal.Of(cause); refused != nil {
			return &supervisorPublicError{message: explained(message, refused.Error()), cause: err}
		}
	}
	return Public(message, err)
}

func explained(message, detail string) string {
	if detail == "" {
		return message
	}
	if !strings.HasSuffix(message, ".") {
		message += "."
	}
	return message + " " + detail
}

func Detail(reason string) string {
	switch reason {
	case "identity_conflict":
		return "Saved supervisor identities conflict; state was preserved."
	case "transition_pending":
		return "A saved supervisor transition must finish before admission. " +
			"Inspect delegate supervisor status --json with the same root arguments. " +
			"If it reports an installation upgrade, keep its operation ID and follow that operation's reported guidance."
	case "published_pair_unavailable_live":
		return "The published executables are unavailable while their daemon is live; run supervisor migrate with the same root."
	case "predecessor_pair_unavailable":
		return "The exact predecessor executable pair is unavailable; use supervisor migrate with the same root."
	case "historical_target_not_ready":
		return "The historical supervisor is not ready. Automatic migration of a stopped historical generation is unavailable; state was preserved."
	case "active_work":
		return "Wait for queued or running work before migrating."
	case "observation_failed":
		return "Supervisor observation could not establish a safe recovery action."
	case supervisordiagnostic.GUISessionUnresolvedReason:
		return "A helper in the macOS GUI login session did not complete the runtime start with a classified outcome; state was preserved. " +
			"Inspect delegate supervisor status --json with the same root arguments before any new attempt; " +
			"rerunning the same command joins the same owner election instead of starting a second runtime."
	case "state_unreadable":
		return "Supervisor state could not be validated; state was preserved."
	case "supervisor_start_in_progress":
		return StartInProgress + " Run the same command again."
	case "endpoint_owner_unknown":
		return "The supervisor endpoint refuses connections and its recorded process is unknown; state was preserved."
	case "endpoint_refused_live":
		return "The supervisor endpoint refuses connections while its recorded process is present; state was preserved."
	default:
		return runtimeRestartFailureDetail(reason)
	}
}

func runtimeRestartFailureDetail(reason string) string {
	switch reason {
	case "runtime_restart_pending":
		return "An unfinished runtime restart is blocking admission; retain the original startup token."
	case "successor_owner_pending":
		return "Closure of the recorded successor owner is not yet proven; state was preserved."
	case "historical_owner_pending":
		return "The old daemon closed, but an earlier released resident has not exited yet; state was preserved. Repeat the same restart."
	case "successor_retirement_limit":
		return "This runtime restart reached its recovery limit; state was preserved."
	case "successor_birth_unknown":
		return "The successor daemon birth is unknown; state was preserved."
	case "successor_not_ready":
		return "Successor daemon readiness could not be established; state was preserved."
	case "successor_wait_custody_unknown":
		return "Daemon Wait custody could not be established; state was preserved."
	case "runtime_restart_custody_unavailable":
		return "The serving resident cannot prove custody of the running daemon, so no restart was requested; state was preserved. " +
			"Inspect delegate supervisor status --runtime-restart --json with the same root arguments."
	default:
		return ""
	}
}
