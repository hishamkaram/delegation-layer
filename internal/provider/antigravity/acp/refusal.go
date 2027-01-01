package acp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/answer"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/setting"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const (
	refusalAuthentication = "authentication-unavailable"
	refusalIdentity       = "identity-mismatch"
	refusalIncomplete     = "incomplete-output"
	refusalInvalid        = "invalid-output"
	refusalEmpty          = "empty-output"
	refusalFailed         = "provider-failed"
	refusalSealError      = refusalFailed + ": seal_error"
)

// judge returns why the run has no result, or nothing. What Antigravity itself
// reported comes before the seal, whose error only repeats it.
func judge(input predicate.Input, run *protocol, fault error) string {
	if input.Seal.InvocationState == exitrecord.InvocationStartFailed {
		return refusalFailed + ": start_failed"
	}
	if refusal := reported(fault); refusal != "" {
		return refusal
	}
	switch {
	case input.Seal.Error != "":
		return refusalSealError
	case input.Seal.ExitCode != 0:
		return fmt.Sprintf("%s: exit_code=%d", refusalFailed, input.Seal.ExitCode)
	case errors.Is(fault, errIncomplete):
		return refusalIncomplete
	case fault != nil:
		return refusalInvalid
	case !recordedAs(input, run.session):
		return refusalIdentity
	case !slices.ContainsFunc(run.text.Sections(), func(section answer.Section) bool { return section.Nonblank }):
		return refusalEmpty
	default:
		return ""
	}
}

func reported(fault error) string {
	var failure *turnError
	switch {
	case errors.Is(fault, errAuthentication):
		return refusalAuthentication
	case prooferr.DecisionIs(fault, taskfault.ErrIdentityMismatch):
		return refusalIdentity
	case errors.Is(fault, setting.ErrRefused), errors.Is(fault, setting.ErrTwoEfforts):
		return refusalFailed + ": option_refused"
	case errors.As(fault, &failure):
		return refusalFailed + ": " + failure.code
	default:
		return ""
	}
}

func recordedAs(input predicate.Input, session string) bool {
	return input.RecordedSession == nil || (input.RecordedSession.Provider == agycontract.Provider && input.RecordedSession.ConversationID == session)
}

func rejected(seal exitrecord.ProviderExitRecord, refusal string, fault error, run *protocol) taskinterpretation.Interpretation {
	diagnostic, ours := exectransport.RecordFaultDiagnostic(seal.Error)
	if !ours || refusal != refusalSealError {
		diagnostic = explain(refusal, fault)
	}
	return taskinterpretation.Interpretation{
		Verdict:     task.VerdictRejected,
		Refusal:     refusal,
		Usage:       run.usage.Records(taskusage.UsageReliabilityUnreliable),
		Diagnostics: append([]outputdiagnostic.OutputDiagnostic{diagnostic}, run.warnings()...),
	}
}

// warnings are true whatever the verdict is.
func (p *protocol) warnings() []outputdiagnostic.OutputDiagnostic {
	return append(p.usage.Warning("Antigravity"), p.declined.Diagnostics("Antigravity")...)
}

// explain describes a refusal in Delegate's own words. It copies no provider
// text, which stays in the task's raw output.
func explain(refusal string, fault error) outputdiagnostic.OutputDiagnostic {
	switch refusal {
	case refusalAuthentication:
		return outputdiagnostic.OutputDiagnostic{Code: "authentication_unavailable", Message: "Antigravity is not signed in. Sign in with agy, then start the task again."}
	case refusalIdentity:
		return outputdiagnostic.OutputDiagnostic{Code: "identity_mismatch", Message: "The Antigravity conversation did not match the task."}
	case refusalIncomplete:
		return outputdiagnostic.OutputDiagnostic{Code: "incomplete_output", Message: "Antigravity ended before it answered every prompt."}
	case refusalInvalid:
		return outputdiagnostic.OutputDiagnostic{Code: "invalid_output", Message: "Antigravity output did not follow the ACP protocol."}
	case refusalEmpty:
		return outputdiagnostic.OutputDiagnostic{Code: "empty_output", Message: "Antigravity output did not contain a nonblank answer."}
	}
	message := "The Antigravity run failed or was interrupted."
	var failure *turnError
	switch {
	case errors.Is(fault, setting.ErrTwoEfforts):
		message = "The model ID names one effort and --effort names another. Leave out --effort or make them match."
	case errors.Is(fault, setting.ErrRefused):
		message = "Antigravity did not take the " + strings.TrimPrefix(fault.Error(), setting.ErrRefused.Error()+": ") + "."
	case errors.As(fault, &failure):
		message = failure.detail + ". Its message is in the task's raw stdout."
	}
	return outputdiagnostic.OutputDiagnostic{Code: "provider_failed", Message: message}
}
