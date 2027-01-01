package outcome

import (
	"errors"
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

func Diagnostic(parseErr error, refusal string) outputdiagnostic.OutputDiagnostic {
	if setup, ok := setupDiagnostic(refusal); ok {
		return setup
	}
	if sealed, found := strings.CutPrefix(refusal, sealErrorPrefix); found {
		if diagnostic, ours := exectransport.RecordFaultDiagnostic(sealed); ours {
			return diagnostic
		}
	}
	diagnostic := outputdiagnostic.OutputDiagnostic{
		Code:    "provider_output_rejected",
		Message: "Codex output did not satisfy the recorded completion contract.",
	}
	switch {
	case refusal == Malformed:
		diagnostic.Code = "invalid_output"
		diagnostic.Message = "Codex output contained invalid completion metadata."
	case refusal == Identity:
		diagnostic.Code = "identity_mismatch"
		diagnostic.Message = "Codex conversation identity did not match the task."
	case refusal == Incomplete:
		diagnostic.Code = "incomplete_output"
		diagnostic.Message = "Codex output did not contain a complete successful turn."
	case refusal == Empty:
		diagnostic.Code = "empty_output"
		diagnostic.Message = "Codex output did not contain a nonblank final answer."
	case strings.HasPrefix(refusal, ProviderFailed):
		diagnostic.Code = "provider_failed"
		diagnostic.Message = "Codex reported a failed or interrupted turn."
	case refusal == OutputConflict:
		diagnostic.Code = "output_conflict"
		diagnostic.Message = "Codex final answer and optional output artifact disagreed."
	}
	var fieldError *fieldfault.FieldError
	if errors.As(parseErr, &fieldError) && fieldError.Code != "" {
		diagnostic.Code = fieldError.Code
		diagnostic.Field = fieldError.Field
		diagnostic.Offset = fieldError.Offset
	}
	if err := outputdiagnostic.ValidateOutputDiagnostic(diagnostic); err != nil {
		diagnostic.Code = "provider_output_rejected"
		diagnostic.Message = "Codex output did not satisfy the recorded completion contract."
		diagnostic.Field = ""
		diagnostic.Offset = 0
	}
	return diagnostic
}
