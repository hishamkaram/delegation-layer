package interaction

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

// ErrRunIncomplete reports an interactive run that Pi did not finish.
var ErrRunIncomplete = fmt.Errorf("%w: Pi interactive run did not finish", task.ErrEvidenceFault)

// Pi can turn the brief down before any run starts.
var (
	ErrBriefRefused     = errors.New("pi refused the task")
	ErrBriefHandled     = errors.New("a Pi extension handled the task without starting a run")
	ErrBriefUnconfirmed = errors.New("pi did not confirm that it started the task")
)

var errAlreadySettled = errors.New("pi had already finished when this message arrived")

// Reasons of rejected guidance.
const (
	reasonUnread  = "Pi finished before it read this message"
	reasonRefused = "Pi refused this message"
	reasonHandled = "a Pi extension handled this message instead of passing it on"
)

// explain describes the fault that stopped the run before it started. ok is
// false when the turn rules explain the result better.
func explain(fault error) (diagnostic outputdiagnostic.OutputDiagnostic, ok bool) {
	switch {
	case errors.Is(fault, ErrBriefRefused):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "brief_refused",
			Message: "Pi refused the task before it started. Read Pi's reason with delegate attach; a missing sign-in or model is the usual cause.",
		}, true
	case errors.Is(fault, ErrBriefHandled):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "brief_handled_by_extension",
			Message: "A Pi extension handled the task and started no run, so there is no answer. Check whether the brief starts with an extension command.",
		}, true
	case errors.Is(fault, ErrBriefUnconfirmed):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "brief_unconfirmed",
			Message: "Pi did not confirm that it started the task. Update Pi, or run the task without interactive mode.",
		}, true
	default:
		return outputdiagnostic.OutputDiagnostic{}, false
	}
}

// declinedDialog is reported beside any result, because an extension that got
// no answer can have changed what Pi did.
func declinedDialog() outputdiagnostic.OutputDiagnostic {
	return outputdiagnostic.OutputDiagnostic{
		Code:    "extension_question_declined",
		Message: "A Pi extension asked a question during this task. Delegate declined it, because it never answers for a person.",
	}
}

// blockedStartup explains a run that never began, however it then ended.
func blockedStartup() outputdiagnostic.OutputDiagnostic {
	return outputdiagnostic.OutputDiagnostic{
		Code:    "startup_blocked_by_extension",
		Message: "A Pi extension asked a question while Pi was starting, and Pi did not continue. Delegate declines such questions. Read the question with delegate attach, then change or disable the extension.",
	}
}

// questionAtExit is reported beside any result and any fault. Only a Pi that
// closed by itself publishes its answer, because a stopped one can also have
// been cancelled.
func questionAtExit() outputdiagnostic.OutputDiagnostic {
	return outputdiagnostic.OutputDiagnostic{
		Code:    "extension_question_at_exit",
		Message: "A Pi extension asked a question while Pi was closing, when nobody could answer. If that kept Pi from closing, there is no result, but delegate attach still shows what Pi wrote. Change or disable the extension.",
	}
}
