package teamrun

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamfeedback"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Backend interface {
	Teams(context.Context, app.Arguments, io.Reader) (teamcommand.Response, error)
}

func Handler(backend Backend) ui.Handler {
	return func(ctx context.Context, a app.Arguments) ui.Feedback {
		var input io.Reader
		if a.TeamDefinitionBytes != nil {
			if a.TeamDefinition != "" {
				return ui.Feedback{Title: "Team", Err: fmt.Errorf("choose a definition file or inline JSON, not both")}
			}
			input = strings.NewReader(string(a.TeamDefinitionBytes))
		}
		response, err := backend.Teams(ctx, a, input)
		return teamfeedback.Describe(a.TeamAction, response, err)
	}
}
