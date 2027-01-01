package presentation

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/details"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/internal/framefixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestMeasureUsesOneChromeBudgetAndDerivedSplit(t *testing.T) {
	columns := framefixture.TaskPage().Columns
	for _, tc := range []struct {
		name          string
		width, height int
		split         bool
		list, detail  int
	}{
		{name: "ordinary", width: 120, height: 35, list: 118},
		{name: "before split", width: 154, height: 40, list: 152},
		{name: "split boundary", width: 155, height: 20, split: true, list: 108, detail: 44},
		{name: "short terminal", width: 220, height: 19, list: 218},
		{name: "wide", width: 220, height: 40, split: true, list: 108, detail: 109},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Measure(tc.width, tc.height, 5, 3, columns, DetailsWidth)
			if got.Split != tc.split || got.ListWidth != tc.list || got.DetailWidth != tc.detail || got.FrameHeight != tc.height-8 || got.BodyHeight != tc.height-10 || got.ContentWidth != tc.width-2 {
				t.Fatalf("layout = %+v, want split=%v list=%d detail=%d frame=%d inner=%d", got, tc.split, tc.list, tc.detail, tc.height-8, tc.height-10)
			}
		})
	}
	if got := Measure(38, 12, 10, 10, nil, DetailsWidth); got.BodyHeight != 0 || got.Split {
		t.Fatalf("chrome overflow allocated content: %+v", got)
	}
}

func TestAConversationNeedsLessWidthThanDetails(t *testing.T) {
	columns := []ui.Column{{Title: "Task ID", Width: 16}, {Title: "State", Width: 15}}
	for _, tc := range []struct{ width, height, list, side int }{{99, 20, 97, 0}, {100, 20, 35, 62}, {100, 19, 98, 0}, {170, 40, 35, 132}} {
		got := Measure(tc.width, tc.height, 5, 3, columns, ConversationWidth)
		if got.Split != (tc.side > 0) || got.ListWidth != tc.list || got.DetailWidth != tc.side {
			t.Errorf("%dx%d gives %+v", tc.width, tc.height, got)
		}
	}
}

func TestPanelKeepsRoundedBounds(t *testing.T) {
	for _, layout := range []Layout{Measure(1, 12, 0, 0, nil, DetailsWidth), Measure(38, 1, 0, 0, nil, DetailsWidth)} {
		if got := Panel("Tasks", "content", layout); got != "" {
			t.Fatalf("pane exceeded an unusable terminal budget: %q", got)
		}
	}
	for _, size := range []struct{ width, height int }{{38, 4}, {80, 18}, {120, 28}} {
		layout := Measure(size.width, size.height, 0, 0, nil, DetailsWidth)
		plain := ansi.Strip(Panel("Teams", "selected\nrow", layout))
		framefixture.AssertFits(t, plain, size.width, size.height)
		lines := strings.Split(plain, "\n")
		if len(lines) != size.height || !strings.HasPrefix(lines[0], "╭─ Teams ") || !strings.HasSuffix(lines[0], "╮") || !strings.HasPrefix(lines[len(lines)-1], "╰") || !strings.HasSuffix(lines[len(lines)-1], "╯") {
			t.Fatalf("rounded bounds changed for %dx%d: %q", size.width, size.height, plain)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != size.width {
				t.Fatalf("pane did not fill its width: %q", line)
			}
		}
	}
}

func TestSplitPanelKeepsContinuousDivider(t *testing.T) {
	layout := Measure(155, 20, 5, 3, framefixture.TaskPage().Columns, DetailsWidth)
	plain := ansi.Strip(SplitPanel("Tasks", "Task details", "left", "right", layout))
	lines := strings.Split(plain, "\n")
	framefixture.AssertFits(t, plain, 155, 12)
	if len(lines) != 12 {
		t.Fatalf("split frame has %d rows, want 12", len(lines))
	}
	for i, line := range lines {
		junction := "│"
		if i == 0 {
			junction = "┬"
		} else if i == len(lines)-1 {
			junction = "┴"
		}
		suffix, found := framefixture.PrefixAtDisplayColumn(line, 109)
		if !found || !strings.HasPrefix(suffix, junction) || ansi.StringWidth(line) != 155 {
			t.Fatalf("split divider broke at row %d: %q", i, line)
		}
	}
}

func TestSemanticColorsUseExplicitRolesAndKeepPlainMeaning(t *testing.T) {
	page := framefixture.TaskPage()
	page.Entries[0].Cells[1].Text = "committed"
	page.Entries[0].Cells[2].Role = ui.RolePositive
	page.Entries[0].Cells[3] = ui.Cell{Text: "running", Role: ui.RoleWarning}
	page.Entries[0].Cells[4] = ui.Cell{Text: "rejected", Role: ui.RoleNegative}
	output := table.Table(page, 1, 108, 5, 0)
	row := strings.Split(output, "\n")[2]
	for _, colored := range []string{"\x1b[32madmitted", "\x1b[33mrunning", "\x1b[31mrejected"} {
		if !strings.Contains(row, colored) {
			t.Fatalf("explicit lifecycle role lost its color %q: %q", colored, row)
		}
	}
	if !strings.Contains(row, "  committed") {
		t.Fatalf("arbitrary provider text was classified as lifecycle evidence: %q", row)
	}
	selected := strings.Split(table.Table(page, 0, 108, 5, 0), "\n")[2]
	if !strings.Contains(selected, "\x1b[1;7m") || strings.Contains(selected, "\x1b[32m") || strings.Contains(selected, "\x1b[33m") || strings.Contains(selected, "\x1b[31m") {
		t.Fatalf("selected row lost native reverse contrast or inverted semantic colors: %q", selected)
	}
	plain := ansi.Strip(output)
	for _, label := range []string{"committed", "admitted", "running", "rejected", "> remote:", "! undetermined"} {
		if !strings.Contains(plain, label) {
			t.Fatalf("color replaced authoritative text %q: %q", label, plain)
		}
	}
	entry := ui.Entry{Details: []ui.DetailGroup{{Title: "Evidence", Fields: []ui.DetailField{{Label: "Publication", Value: "rejected", Role: ui.RoleNegative}}}}}
	details := details.DetailText(entry)
	if !strings.Contains(details, "\x1b[31mrejected") || !strings.Contains(ansi.Strip(details), "Evidence ──\nPublication: rejected") {
		t.Fatalf("detail groups lost semantic color or labels: %q", details)
	}
}
