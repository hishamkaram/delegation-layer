package closing

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

func Render(pending []session.Operation, width, height int) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Waiting for %d session operation(s). f: force-exit confirmation\n", len(pending))
	visible := min(len(pending), max(1, height-13))
	for _, operation := range pending[:visible] {
		fmt.Fprintf(&text, "\n• %s", style.OneLine(operation.Reference.Description, width-6))
	}
	if len(pending) > visible {
		fmt.Fprintf(&text, "\n… and %d more; force exit prints all reconciliation references", len(pending)-visible)
	}
	return text.String()
}
