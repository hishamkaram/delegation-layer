package infrastructure

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uiresult "github.com/hishamkaram/delegation-layer/internal/tui/ui/result"
)

func Describe(result app.OperationResult) ui.Feedback {
	feedback := uiresult.Describe(result)
	var extra []string
	if s := result.Response.SupervisorControl; s != nil {
		extra = append(extra, fmt.Sprintf("Supervisor action: %s\nState: %s", s.Action, s.State))
	}
	if s := result.Response.SupervisorOwner; s != nil {
		extra = append(extra, fmt.Sprintf("Infrastructure owner: %+v", *s))
	}
	if s := result.Response.Scheduler; s != nil {
		extra = append(extra, fmt.Sprintf("Scheduler: %s\nReady: %t\nNext: %s\nForeground serve arguments: %q", s.State, s.Ready, s.NextAction, s.ServeCommand))
	}
	feedback.Body = strings.Join(append([]string{feedback.Body}, extra...), "\n")
	return feedback
}
