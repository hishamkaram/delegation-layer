package framefixture

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TaskPage() ui.Page {
	return ui.Page{
		Columns: []ui.Column{
			{Title: "Task ID", Width: 16},
			{Title: "Provider", Width: 18},
			{Title: "Admission", Width: 14},
			{Title: "Liveness", Width: 14},
			{Title: "Publication", Width: 14},
			{Title: "Created", Width: 20},
		},
		Entries: []ui.Entry{
			{ID: strings.Repeat("a", 32), Cells: []ui.Cell{
				{Text: strings.Repeat("a", 32)},
				{Text: "claude:print"},
				{Text: "admitted"},
				{Text: "undetermined"},
				{Text: "committed"},
				{Text: "2026-11-10T07:00:00Z"},
			}},
			{ID: "remote:" + strings.Repeat("b", 32), Cells: []ui.Cell{
				{Text: "remote:" + strings.Repeat("b", 32)},
				{Text: "日本語 provider"},
				{Text: "not observed"},
				{Text: "undetermined", Fault: true},
				{Text: "unknown"},
				{Text: "unknown"},
			}},
		},
	}
}
