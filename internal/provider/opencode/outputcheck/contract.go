package outputcheck

import (
	"errors"
	"fmt"
	"io"
	"strings"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const (
	Malformed      = "invalid-output"
	Identity       = "identity-mismatch"
	Incomplete     = "incomplete-output"
	Empty          = "empty-output"
	ProviderFailed = "provider-failed"
)

func ValidSessionID(id string) bool {
	if len(id) < 5 || len(id) > 128 || !strings.HasPrefix(id, "ses_") {
		return false
	}
	for _, value := range id[4:] {
		if (value < 'a' || value > 'z') && (value < 'A' || value > 'Z') && (value < '0' || value > '9') && value != '_' && value != '-' {
			return false
		}
	}
	return true
}

func ValidateInput(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) error {
	if !input.Seal.Predicate.Equal(reference) {
		return fmt.Errorf("%w: OpenCode predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("nil OpenCode evidence")
	}
	if out == nil {
		return errors.New("nil OpenCode answer sink")
	}
	return nil
}

func Diagnostic(refusal string) outputdiagnostic.OutputDiagnostic {
	diagnostic := outputdiagnostic.OutputDiagnostic{
		Code:    "provider_output_rejected",
		Message: "OpenCode output did not satisfy the recorded completion contract.",
	}
	switch {
	case refusal == Malformed:
		diagnostic.Code = "invalid_output"
		diagnostic.Message = "OpenCode output contained invalid completion metadata."
	case refusal == Identity:
		diagnostic.Code = "identity_mismatch"
		diagnostic.Message = "OpenCode session identity did not match the task."
	case refusal == Incomplete:
		diagnostic.Code = "incomplete_output"
		diagnostic.Message = "OpenCode output did not contain a complete stopped step."
	case refusal == Empty:
		diagnostic.Code = "empty_output"
		diagnostic.Message = "OpenCode output did not contain a nonblank final answer."
	case strings.HasPrefix(refusal, ProviderFailed):
		diagnostic.Code = "provider_failed"
		diagnostic.Message = "OpenCode reported a failed or interrupted step."
	}
	return diagnostic
}

func SealRefusal(seal exitrecord.ProviderExitRecord) string {
	if seal.InvocationState == exitrecord.InvocationStartFailed {
		return ProviderFailed + ": start_failed: " + seal.Error
	}
	if seal.Error != "" {
		return ProviderFailed + ": seal_error: " + seal.Error
	}
	if seal.ExitCode != 0 {
		return fmt.Sprintf("%s: exit_code=%d", ProviderFailed, seal.ExitCode)
	}
	return ""
}

func IdentityMatches(input predicate.Input, sessionID string) bool {
	if !ValidSessionID(sessionID) {
		return false
	}
	if input.ExpectedSession.Required {
		if !ValidSessionID(input.ExpectedSession.ID) || input.ExpectedSession.ID != sessionID {
			return false
		}
	} else if input.ExpectedSession.ID != "" {
		return false
	}
	if input.RecordedSession != nil && (input.RecordedSession.Provider != opconfig.ProviderOpenCodeRun || input.RecordedSession.ConversationID != sessionID) {
		return false
	}
	return true
}

func RejectedWithUsage(reason string, usage []taskusage.UsageMetadata) taskinterpretation.Interpretation {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: reason, Usage: usage}
}
