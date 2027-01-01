package block

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

const (
	// maxSummaryRows and maxOutputRows keep one step from filling the screen.
	maxSummaryRows = 3
	maxOutputRows  = 3
)

func step(tool conversation.Tool, width int) []Row {
	role := ui.RoleNeutral
	if tool.Troubled {
		role = ui.RoleNegative
	}
	title := "• " + tool.Name
	if tool.Summary != "" {
		title += ": " + tool.Summary
	}
	if tool.SummaryTruncated {
		title += "…"
	}
	shown := rows(title, width, Row{Role: role})
	if len(shown) > maxSummaryRows {
		shown = shown[:maxSummaryRows]
		last := &shown[maxSummaryRows-1]
		last.Text = ansi.Truncate(last.Text, max(0, width-1), "") + "…"
	}
	return append(append(shown, rows(stepFact(tool), width, Row{Role: role})...), printed(tool, width)...)
}

func stepFact(tool conversation.Tool) string {
	fact := "  " + tool.Status
	if tool.ExitCode != nil {
		fact += fmt.Sprintf(" · exit %d", *tool.ExitCode)
	}
	if tool.Printed > 0 {
		fact += fmt.Sprintf(" · %s of output", size(tool.Printed))
	}
	return fact
}

// printed shows the end of what the step wrote.
func printed(tool conversation.Tool, width int) []Row {
	const edge = "  │ "
	lines := wrapping.Rows(strings.TrimRight(tool.Tail, " \n\r\t"), max(1, width-len([]rune(edge))))
	lines = lines[max(0, len(lines)-maxOutputRows):]
	shown := make([]Row, len(lines))
	for index, line := range lines {
		shown[index] = Row{Text: ansi.Truncate(edge+line, width, "")}
	}
	return shown
}

// remark is one sentence about the watch or from the provider itself.
func remark(entry *conversation.Entry, width int) []Row {
	role, text := ui.RoleNeutral, ""
	switch entry.Kind {
	case conversation.Notice:
		role, text = ui.RoleWarning, "Provider: "+entry.Note.Text
		if entry.Note.Truncated {
			text += "…"
		}
	case conversation.Undescribed:
		text = "Output that this release cannot show: " + entry.Note.Text
	case conversation.Skipped:
		text = fmt.Sprintf("%s of earlier output is not shown. delegate attach TASK_ID --all-output shows it.", size(entry.SkippedBytes))
	case conversation.OrderUnknown:
		text = "This task's records do not say when its questions and messages came among the output. They may stand in the wrong place."
	case conversation.Speech, conversation.Result, conversation.Rejected, conversation.Step, conversation.Question, conversation.Message:
	}
	if entry.Note.Failure {
		role = ui.RoleNegative
	}
	return append([]Row{{}}, rows(text, width, Row{Role: role})...)
}

func size(bytes int64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", bytes)
}
