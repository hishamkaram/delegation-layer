package table

import "github.com/hishamkaram/delegation-layer/internal/tui/ui"

// Essential returns the page with only the columns that stay beside a
// conversation, or the page itself if it names none. A row that does not match
// its columns stays marked as unavailable.
func Essential(page ui.Page) ui.Page {
	var kept []int
	var columns []ui.Column
	for index, column := range page.Columns {
		if column.Essential {
			kept, columns = append(kept, index), append(columns, column)
		}
	}
	if len(kept) == 0 {
		return page
	}
	entries := make([]ui.Entry, len(page.Entries))
	for row, entry := range page.Entries {
		if len(entry.Cells) == len(page.Columns) {
			cells := make([]ui.Cell, len(kept))
			for to, from := range kept {
				cells[to] = entry.Cells[from]
			}
			entry.Cells = cells
		} else {
			entry.Cells = nil
		}
		entries[row] = entry
	}
	page.Columns, page.Entries = columns, entries
	return page
}
