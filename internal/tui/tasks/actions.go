package tasks

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/content"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/continuation"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/control"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/waiting"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func (v views) globalActions() []ui.Action {
	return []ui.Action{
		dispatch.New(v.backend, v.base, v.cwd, false),
		dispatch.New(v.backend, v.base, v.cwd, true),
		control.New(v.backend, v.base, "status", ""),
		control.New(v.backend, v.base, "collect", ""),
		content.Result(v.backend, v.base, ""),
		content.LogRange(v.backend, v.base, ""),
		control.New(v.backend, v.base, "cancel", ""),
		continuation.New(v.backend, v.base, ""),
		control.New(v.backend, v.base, "events", ""),
		control.New(v.backend, v.base, "logs", ""),
		interaction.Reply(v.backend, v.base, ""),
		interaction.Steer(v.backend, v.base, ""),
		control.New(v.backend, v.base, "recheck", ""),
		waiting.New(v.backend, v.base),
	}
}

func isRemote(id string) bool { return strings.HasPrefix(id, "remote:") }

func (v views) taskActions(id string) []ui.Action {
	result := []ui.Action{
		control.New(v.backend, v.base, "status", id),
		control.New(v.backend, v.base, "collect", id),
		content.Result(v.backend, v.base, id),
		content.LogRange(v.backend, v.base, id),
		control.New(v.backend, v.base, "cancel", id),
		control.New(v.backend, v.base, "events", id),
		control.New(v.backend, v.base, "logs", id),
	}
	successor := continuation.New(v.backend, v.base, id)
	recheck := control.New(v.backend, v.base, "recheck", id)
	if isRemote(id) {
		// A local task is answered and guided in its conversation.
		result = append(result, interaction.Reply(v.backend, v.base, id), interaction.Steer(v.backend, v.base, id))
		successor.Disabled = "Remote continuation is not supported by the existing contract."
		recheck.Disabled = "Remote recheck is not supported by the existing contract."
	}
	return append(result, successor, recheck)
}
