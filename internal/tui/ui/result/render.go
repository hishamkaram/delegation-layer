package result

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Describe(result app.OperationResult) ui.Feedback {
	response := result.Response
	var lines []string
	if response.TaskID != "" {
		lines = append(lines, "Task: "+response.TaskID)
	}
	if response.Admission != "" {
		lines = append(lines, "Admission: "+response.Admission, "Liveness: "+response.Liveness, "Publication: "+response.Publication)
	}
	if response.Status != "" {
		lines = append(lines, "Status: "+response.Status)
	}
	if response.Failure != nil {
		lines = append(lines, "Failure: "+response.Failure.Code, "Next action: "+response.Failure.NextAction)
	}
	if response.Pending != nil {
		lines = append(lines, fmt.Sprintf("Pending: %+v", *response.Pending))
	}
	if result.Remote != nil {
		lines = append(lines, "Remote: "+result.Remote.TaskID, "Connectivity: "+result.Remote.Connectivity)
	}
	if result.Err != nil {
		lines = append(lines, result.Err.Error())
	}
	return ui.Feedback{Title: response.Command, Body: strings.Join(lines, "\n"), Err: result.Err, RestartRequired: result.RestartRequired}
}
