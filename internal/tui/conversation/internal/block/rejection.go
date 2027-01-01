package block

import (
	"fmt"

	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// rejection gives each reason with what helps to find it in the task's logs.
func rejection(reasons []taskdiagnostic.OutputDiagnostic, width int) []Row {
	shown := heading("Result rejected", "", ui.RoleNegative, width)
	if len(reasons) == 0 {
		return append(shown, rows("No reason was recorded.", width, Row{})...)
	}
	for _, reason := range reasons {
		place := reason.Code
		if reason.Field != "" {
			place += ", field " + reason.Field
		}
		if reason.Event > 0 {
			place += fmt.Sprintf(", event %d", reason.Event)
		}
		if reason.Offset > 0 {
			place += fmt.Sprintf(", byte %d", reason.Offset)
		}
		shown = append(shown, rows(fmt.Sprintf("- %s (%s)", reason.Message, place), width, Row{})...)
	}
	return shown
}
