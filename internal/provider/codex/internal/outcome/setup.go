package outcome

import (
	"errors"
	"fmt"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

// ErrInteractiveTurnIncomplete reports an interactive run without a successful turn.
var ErrInteractiveTurnIncomplete = fmt.Errorf("%w: Codex interactive turn did not complete successfully", task.ErrEvidenceFault)

// Interactive setup refuses with these errors before it sends the task.
var (
	ErrStartupDirectory      = errors.New("codex did not start in the task directory")
	ErrFullAccessUnconfirmed = fmt.Errorf("codex did not confirm the requested full-access sandbox: %w", &providerpermission.UnsupportedPermissionError{
		Provider: cxcontract.Provider, Requested: cxcontract.UnrestrictedMode, Supported: []string{cxcontract.Mode, cxcontract.WorkspaceWriteMode},
	})
	ErrSandboxUnconfirmed = errors.New("codex did not confirm the requested sandbox")
	ErrModelUnconfirmed   = errors.New("codex did not confirm the requested model")
	ErrEffortUnconfirmed  = errors.New("codex did not confirm the requested effort")
)

// sealedSetupRefusal is the refusal replay reads when err alone stopped setup.
// The turn is then necessarily incomplete too.
func sealedSetupRefusal(err error) string {
	return sealErrorPrefix + exectransport.InteractionFault(errors.Join(err, ErrInteractiveTurnIncomplete))
}

// setupDiagnostic explains a setup refusal. Any additional fault keeps the
// generic diagnostic.
func setupDiagnostic(refusal string) (outputdiagnostic.OutputDiagnostic, bool) {
	switch refusal {
	case sealedSetupRefusal(ErrStartupDirectory):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "startup_directory_mismatch",
			Message: "Codex did not start in the task directory, so the task was not sent. Check that the codex command does not change directory before it starts Codex.",
		}, true
	case sealedSetupRefusal(ErrFullAccessUnconfirmed):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "full_access_unconfirmed",
			Message: "Codex did not confirm full access, so the task was not sent. Check for a Codex policy that limits permissions, or request workspace-write.",
		}, true
	case sealedSetupRefusal(ErrSandboxUnconfirmed):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "sandbox_unconfirmed",
			Message: "Codex did not confirm the requested sandbox, so the task was not sent. Check for a Codex policy or configuration that changes the sandbox.",
		}, true
	case sealedSetupRefusal(ErrModelUnconfirmed):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "model_unconfirmed",
			Message: "Codex did not confirm the requested model, so the task was not sent. Check for a Codex policy or configuration that changes the model.",
		}, true
	case sealedSetupRefusal(ErrEffortUnconfirmed):
		return outputdiagnostic.OutputDiagnostic{
			Code:    "effort_unconfirmed",
			Message: "Codex did not confirm the requested effort, so the task was not sent. Check for a Codex policy or configuration that changes the effort.",
		}, true
	default:
		return outputdiagnostic.OutputDiagnostic{}, false
	}
}

// OnlyTurnFailed reports whether a seal records a turn that Codex itself ended
// as failed, with no other fault that could explain the refusal.
func OnlyTurnFailed(seal exitrecord.ProviderExitRecord) bool {
	return seal.InvocationState == exitrecord.InvocationStarted && seal.ExitCode == 0 && seal.Error == exectransport.InteractionFault(ErrInteractiveTurnIncomplete)
}
