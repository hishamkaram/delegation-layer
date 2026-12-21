package schedulefeedback

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uiresult "github.com/hishamkaram/delegation-layer/internal/tui/ui/result"
)

func Describe(a app.Arguments, result app.OperationResult) ui.Feedback {
	feedback := uiresult.Describe(result)
	feedback.Title = "Schedule " + strings.TrimSpace(a.ScheduleAction+" "+a.SchedulePolicyOperation)
	if item := result.Response.Schedule; item != nil {
		feedback.Body = fmt.Sprintf("Schedule: %s\nState: %s\nSaved: %t\nNext: %s\n", item.ID, item.State, item.Saved, item.NextAction)
	}
	if h := result.Response.ScheduleHealth; h != nil {
		feedback.Body = fmt.Sprintf("Schedule: %s\nConsecutive non-committed: %d\nDominant failure: %s\nCoverage complete: %t\nUnresolved: %d\n", h.ScheduleID, h.ConsecutiveNonCommitted, h.DominantFailureCode, h.Complete, h.Unresolved)
		if h.LastCommitted != nil {
			feedback.Body += fmt.Sprintf("Last committed: %s (due %s)\n", h.LastCommitted.TaskID, h.LastCommitted.Due.Format(time.RFC3339))
		}
		if h.Hold != nil {
			feedback.Body += fmt.Sprintf("Quota hold: until %s\n", h.Hold.Until.Format(time.RFC3339))
		}
	}
	if p := result.Response.SchedulePolicy; p != nil {
		feedback.Body = fmt.Sprintf("Quota hold enabled: %t\nMaximum hold: %s\nRevision: %d\n", p.Enabled, p.MaxHold, p.Revision)
	}
	if a.ScheduleAction == "show" || a.ScheduleAction == "history" || a.ScheduleAction == "execution" {
		encoded, encodeErr := json.MarshalIndent(result.Response, "", "  ")
		if encodeErr != nil {
			feedback.Err = encodeErr
			return feedback
		}
		feedback.Body = string(encoded)
	}
	return feedback
}
