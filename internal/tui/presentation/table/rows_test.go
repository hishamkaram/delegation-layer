package table_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/internal/framefixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestTableAlignsIndependentFieldsByDisplayWidth(t *testing.T) {
	page := framefixture.TaskPage()
	output := ansi.Strip(table.Table(page, 1, 108, 8, 0))
	lines := strings.Split(output, "\n")
	if lines[1] != strings.Repeat("─", 108) {
		t.Fatalf("header rule does not span the table: %q", lines[1])
	}
	rows := append([]string{lines[0]}, lines[2:]...)
	for row, fields := range [][]string{
		{"Task ID", "Provider", "Admission", "Liveness", "Publication", "Created"},
		{"aaaaaaaaaaaaaaa…", "claude:print", "admitted", "undetermined", "committed", "2026-11-10T07:00:00Z"},
		{"remote:bbbbbbbb…", "日本語 provider", "not observed", "! undetermined", "unknown", "unknown"},
	} {
		starts := []int{2, 20, 40, 56, 72, 88}
		for column, field := range fields {
			// The last row has two literal unknown values; search from the
			// expected preceding field boundary, not the first string match.
			prefix, found := framefixture.PrefixAtDisplayColumn(rows[row], starts[column])
			if !found || !strings.HasPrefix(prefix, field) {
				t.Fatalf("row %d column %d not aligned at %d: %q", row, column, starts[column], rows[row])
			}
		}
	}
	if !strings.HasPrefix(rows[2], "> ") {
		t.Fatalf("selected row marker missing after stripping styles: %q", rows[2])
	}
	if page.Entries[1].ID != "remote:"+strings.Repeat("b", 32) {
		t.Fatal("rendering changed task identity")
	}
}

func TestTableViewportKeepsIdentityAndWholeColumns(t *testing.T) {
	page := framefixture.TaskPage()
	for _, width := range []int{38, 60, 80, 100, 108, 170} {
		for offset := 0; offset < 5; offset++ {
			output := ansi.Strip(table.Table(page, 1, width, 3, offset))
			framefixture.AssertFits(t, output, width, 3)
			lines := strings.Split(output, "\n")
			if !strings.Contains(lines[0], "Task ID") || !strings.HasPrefix(lines[2], "> remote:") {
				t.Fatalf("width=%d offset=%d lost frozen identity: %q", width, offset, output)
			}
		}
	}
	atStart := ansi.Strip(table.Table(page, 0, 38, 3, 0))
	atEnd := ansi.Strip(table.Table(page, 0, 38, 3, 4))
	if !strings.Contains(atStart, "Provider") || strings.Contains(atStart, "Admission") || !strings.Contains(atEnd, "Created") {
		t.Fatalf("narrow table split a column or failed to pan: start=%q end=%q", atStart, atEnd)
	}
	if got := table.Overflow(page.Columns, 38, 0); got != "+4 ▶" {
		t.Fatalf("start overflow = %q", got)
	}
	if got := table.Overflow(page.Columns, 38, 4); got != "◀ +4" {
		t.Fatalf("end overflow = %q", got)
	}
	if got := table.ClampOffset(page.Columns, 108, 4); got != 0 {
		t.Fatalf("wide resize retained hidden columns: offset=%d", got)
	}
	if got := table.ClampOffset(page.Columns, 38, 99); got != 4 {
		t.Fatalf("oversized offset = %d", got)
	}
	before := presentation.Measure(109, 24, 5, 2, page.Columns, presentation.DetailsWidth)
	full := presentation.Measure(110, 24, 5, 2, page.Columns, presentation.DetailsWidth)
	beforeRow := ansi.Strip(table.Table(page, 0, before.ListWidth, 2, 0))
	fullRow := ansi.Strip(table.Table(page, 0, full.ListWidth, 2, 0))
	if !strings.Contains(beforeRow, "aaaaaaaaaaa…") || !strings.Contains(fullRow, "aaaaaaaaaaaaaaa…") {
		t.Fatal("table fit does not include both border columns")
	}
}

func TestTableBoundsAndVisibleContractFaults(t *testing.T) {
	page := framefixture.TaskPage()
	page.Entries = append(page.Entries, page.Entries[0], page.Entries[1])
	output := ansi.Strip(table.Table(page, 3, 108, 2, 0))
	framefixture.AssertFits(t, output, 108, 2)
	if !strings.HasPrefix(strings.Split(output, "\n")[1], "> remote:") {
		t.Fatalf("selected row fell outside viewport: %q", output)
	}
	page.Entries = nil
	if output = ansi.Strip(table.Table(page, 0, 108, 3, 0)); !strings.Contains(output, "Task ID") || !strings.Contains(output, "No records") {
		t.Fatalf("empty table lost header or empty state: %q", output)
	}
	page.Entries = []ui.Entry{{Cells: []ui.Cell{{Text: "invalid"}}}}
	if output = ansi.Strip(table.Table(page, 0, 108, 3, 0)); !strings.Contains(output, "cell count mismatch") {
		t.Fatalf("invalid row was silently accepted: %q", output)
	}
	page.Columns[0].Width = 0
	if output = ansi.Strip(table.Table(page, 0, 80, 3, 0)); !strings.Contains(output, "invalid column widths") {
		t.Fatalf("invalid column was silently accepted: %q", output)
	}
}

func TestUntrustedControlsNeverReachRenderedValues(t *testing.T) {
	poison := "visible\x1b]52;c;clipboard\a\x1b[31mred\x1b[0m\x1b[2J\n\tend\u202e"
	page := framefixture.TaskPage()
	page.Entries[0].Cells[1].Text = poison
	output := table.Table(page, 0, 108, 3, 0)
	if stripped := ansi.Strip(output); strings.ContainsAny(stripped, "\x1b\a\u202e") || strings.Contains(stripped, "clipboard") || strings.Contains(stripped, "[2J") {
		t.Fatalf("untrusted terminal control survived: %q", output)
	}
	if strings.Contains(output, "\x1b]") || strings.Contains(output, "\x1b[2J") || strings.Contains(output, "\x1b[31m") {
		t.Fatalf("untrusted escape was retained among app styles: %q", output)
	}
	framefixture.AssertFits(t, ansi.Strip(output), 108, 3)
}
