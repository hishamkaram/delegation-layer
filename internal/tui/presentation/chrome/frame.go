package chrome

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/tabs"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// Frame holds only the values that determine the header and footer.
type Frame struct {
	Names                                                                                     []string
	Selected, Width, Height, TableOffset                                                      int
	Root, Cwd, Version, AppliedSearch, PageSearch, Strip, Problem                             string
	Diagnostics, Results                                                                      int
	Columns                                                                                   []ui.Column
	HasContent, HasNext, HasPrevious, HasCoverage, Refreshing, SourceInvalid, RestartRequired bool
	// Conversing means that the keys go to a conversation, not to the list.
	Conversing bool
}

func (m Frame) Header() string {
	header := tabs.Tabs(m.Names, m.Selected, m.Width) + "\n" + style.OneLine("Root: "+m.Root, m.Width)
	if m.Height >= 16 {
		header += "\n" + style.OneLine("Project: "+m.Cwd+" · delegate "+m.Version, m.Width)
	}
	query := "Search: " + m.AppliedSearch + "  (/ edit)"
	if m.PageSearch != m.AppliedSearch && m.HasContent {
		query = "Previous results · Search: " + m.PageSearch + "  (/ edit request)"
	}
	header += "\n" + style.OneLine(query, m.Width)
	strip := m.Strip
	if overflow := table.Overflow(m.Columns, m.geometryWidth(), m.TableOffset); overflow != "" {
		strip = overflow + " · " + strip
	}
	if m.HasCoverage {
		strip = "c info · " + strip
	}
	if m.Height < 16 {
		if status := m.statusText(); status != "" {
			strip = status + " · " + strip
		}
	}
	header += "\n" + style.OneLine(strip, m.Width)
	return header
}

func (m Frame) Footer() string {
	footer := "Tab views · ↑↓ select · Enter open · i details · a actions · / search · ? help · q quit"
	switch {
	case m.Conversing:
		footer = "Esc back to the list · Ctrl-C quit"
	case m.Width < 90:
		footer = "? help · q quit · a actions · Enter"
	}
	// Compact terminals keep warning rows and one table row visible. Taller
	// terminals reserve the status row even when its values are empty.
	if m.Height >= 16 {
		footer = style.OneLine(m.statusText(), m.Width) + "\n" + style.OneLine(footer, m.Width)
	} else {
		footer = style.OneLine(footer, m.Width)
	}
	problem := ""
	if m.Problem != "" {
		problem = "Error: " + m.Problem
	}
	for _, warning := range []string{problem, restartWarning(m.RestartRequired), sourceWarning(m.SourceInvalid)} {
		if warning != "" {
			footer = style.OneLine(warning, m.Width) + "\n" + footer
		}
	}
	return footer
}

func (m Frame) statusText() string {
	var parts []string
	if m.Diagnostics > 0 || m.Results > 0 {
		parts = append(parts, fmt.Sprintf("%d diagnostics (d) · %d results (o)", m.Diagnostics, m.Results))
	}
	if m.PageSearch == m.AppliedSearch && (m.HasNext || m.HasPrevious) {
		parts = append(parts, "n next page · p previous page")
	}
	if m.Refreshing {
		parts = append(parts, "Refreshing…")
	}
	return strings.Join(parts, " · ")
}

func restartWarning(required bool) string {
	if required {
		return "RESTART REQUIRED: reopen context"
	}
	return ""
}

func sourceWarning(invalid bool) string {
	if invalid {
		return "SOURCE CHANGED: reopen context"
	}
	return ""
}

func (m Frame) geometryWidth() int {
	return presentation.Measure(m.Width, m.Height, 0, 0, m.Columns, presentation.DetailsWidth).ListWidth
}
