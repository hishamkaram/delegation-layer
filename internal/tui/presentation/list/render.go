package list

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Render(page ui.Page, cursor, offset int, layout presentation.Layout) string {
	if len(page.Columns) > 0 {
		return table.Table(page, cursor, layout.ListWidth, layout.BodyHeight, offset)
	}
	var out strings.Builder
	summary := strings.TrimSpace(ansi.Wrap(terminal.Safe(page.Summary), max(1, layout.ContentWidth), ""))
	summaryRows := 0
	if summary != "" {
		out.WriteString(summary + "\n")
		summaryRows = strings.Count(summary, "\n") + 1
	}
	count := max(1, layout.BodyHeight-summaryRows)
	start := max(0, cursor-count+1)
	for i := start; i < len(page.Entries) && i < start+count; i++ {
		entry := page.Entries[i]
		line := style.ListRow(entry.Title, entry.Subtitle, layout.ContentWidth, i == cursor)
		fmt.Fprintln(&out, line)
	}
	if len(page.Entries) == 0 {
		out.WriteString("No records in this view. Open actions to inspect an exact ID or create work.")
	}
	return out.String()
}
