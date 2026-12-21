package actionmenu

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Render(actions []ui.Action, cursor int, layout presentation.Layout) string {
	var out strings.Builder
	out.WriteString("Actions — Enter open · Esc back\n\n")
	visible := max(1, layout.BodyHeight-2)
	start := max(0, cursor-visible+1)
	for i := start; i < len(actions) && i < start+visible; i++ {
		action := actions[i]
		prefix := "  "
		if i == cursor {
			prefix = "> "
		}
		disabled := ""
		if action.Disabled != "" {
			disabled = " [unavailable: " + action.Disabled + "]"
		}
		fmt.Fprintln(&out, style.OneLine(prefix+action.Label+disabled, layout.ContentWidth))
	}
	return out.String()
}
