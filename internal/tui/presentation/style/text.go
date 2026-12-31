package style

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

const SelectionWidth = 2

// ListRow shares selection vocabulary with the task table while treating
// legacy section titles/subtitles as neutral, untrusted display text.
func ListRow(title, subtitle string, width int, selected bool) string {
	marker := "  "
	if selected {
		marker = "> "
	}
	return SelectionStyle(marker+PlainCell(title+"  "+subtitle, max(0, width-SelectionWidth)), selected)
}

func Accent(text string) string {
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Cyan).Render(text)
}

func Semantic(text string, role ui.DisplayRole) string {
	style := lipgloss.NewStyle()
	switch role {
	case ui.RolePositive:
		style = style.Foreground(lipgloss.Green)
	case ui.RoleWarning:
		style = style.Foreground(lipgloss.Yellow)
	case ui.RoleNegative:
		style = style.Foreground(lipgloss.Red)
	case ui.RoleAttention:
		style = style.Bold(true).Foreground(lipgloss.Yellow)
	case ui.RoleNeutral:
	}
	return style.Render(text)
}

func Flat(s string) string {
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(terminal.Safe(s))
}

func PlainCell(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return PadLine(ansi.Truncate(Flat(s), width, "…"), width)
}

func PadLine(s string, width int) string {
	s = ansi.Truncate(s, max(0, width), "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func SelectionStyle(s string, selected bool) string {
	if !selected {
		return s
	}
	return lipgloss.NewStyle().Bold(true).Reverse(true).Render(s)
}

func OneLine(s string, width int) string {
	return ansi.Truncate(Flat(s), max(1, width), "…")
}
