package restartreply

import (
	"strings"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Exit/state/report identify pending work. Error is presentation only; check
// its fixture privacy bound without making its human wording a second policy.
func PendingDiagnostic(response controlresponse.Envelope, code int, arguments []string) bool {
	if code != 3 || len(response.Error) > 4096 || response.ErrorTruncated || strings.ContainsAny(response.Error, "/\\\r\n\x00") {
		return false
	}
	return runtimeRestartCLIPendingOperation(response, arguments)
}

func runtimeRestartCLIPendingOperation(response controlresponse.Envelope, arguments []string) bool {
	if len(arguments) != 3 || arguments[0] != "restart" || arguments[1] != "--from-startup" {
		return false
	}
	original, err := infrarestart.ParseRuntimeRestartReference(arguments[2])
	if err != nil || response.RootID != original.RootID || response.SchemaVersion != commandoutput.SchemaVersion || response.Command != "supervisor" {
		return false
	}
	control := response.SupervisorControl
	if control == nil || control.RuntimeRestart == nil {
		return false
	}
	return control.Action == "restart" && control.State == "pending" && control.NextAction == "repeat_same_restart" &&
		control.RuntimeRestart.Phase != infrarestart.RuntimeRestartReady && Validate(original, *control.RuntimeRestart) == nil
}

func Validate(original infrarestart.RuntimeRestartReference, view runtimerestart.Response) error {
	from, err := infrarestart.ParseRuntimeRestartReference(view.FromStartup)
	if err != nil || from != original {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	report := infrarestart.RuntimeRestartReport{From: original.Startup, Phase: view.Phase}
	if view.SuccessorStartup != "" {
		successor, err := infrarestart.ParseRuntimeRestartReference(view.SuccessorStartup)
		if err != nil || successor.RootID != original.RootID {
			return prooferr.Classify(infraorigin.ErrIdentity, err)
		}
		report.Successor = successor.Startup
	}
	return report.Validate()
}
