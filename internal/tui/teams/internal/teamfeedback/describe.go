package teamfeedback

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Describe(action string, response teamcommand.Response, err error) ui.Feedback {
	var body strings.Builder
	fmt.Fprintf(&body, "Team %s: %s\n", action, response.Status)
	if m := response.Mutation; m != nil {
		fmt.Fprintf(&body, "Operation: %s\nRevision: %d\n", m.Operation, m.Revision)
		if m.Reference != nil {
			fmt.Fprintf(&body, "Scope: %s\nTeam: %s\n", m.Reference.Scope, m.Reference.TeamID)
		}
	}
	if d := response.Default; d != nil {
		fmt.Fprintf(&body, "Project default: %s\n", d.State)
		if d.Reference != nil {
			fmt.Fprintf(&body, "%s / %s\n", d.Reference.Scope, d.Reference.TeamID)
		}
	}
	if response.Team != nil {
		encoded, encodeErr := json.MarshalIndent(response.Team, "", "  ")
		if encodeErr != nil {
			return ui.Feedback{Title: "Team", Err: encodeErr}
		}
		body.Write(encoded)
	}
	if response.Failure != nil {
		fmt.Fprintf(&body, "Failure: %s\nNext: %s\n", response.Failure.Code, response.Failure.NextAction)
	}
	return ui.Feedback{Title: "Team " + action, Body: body.String(), Err: err}
}
