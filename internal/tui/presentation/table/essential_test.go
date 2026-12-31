package table_test

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestEssentialKeepsTheNamedColumnsOfEveryRow(t *testing.T) {
	id, state := ui.Column{Title: "Task ID", Width: 16, Essential: true}, ui.Column{Title: "State", Width: 15, Essential: true}
	page := ui.Page{Columns: []ui.Column{id, {Title: "Provider", Width: 17}, state}, Strip: "Dated", Entries: []ui.Entry{
		{ID: "a", Conversation: "a", Cells: []ui.Cell{{Text: "a"}, {Text: "codex"}, {Text: "working", Role: ui.RolePositive}}},
		// Two cells would fit two columns by accident.
		{ID: "b", Cells: []ui.Cell{{Text: "b"}, {Text: "codex"}}},
	}}
	got := table.Essential(page)
	want := ui.Page{Columns: []ui.Column{id, state}, Strip: "Dated", Entries: []ui.Entry{
		{ID: "a", Conversation: "a", Cells: []ui.Cell{{Text: "a"}, {Text: "working", Role: ui.RolePositive}}}, {ID: "b"},
	}}
	if !reflect.DeepEqual(got, want) || len(page.Entries[0].Cells) != 3 {
		t.Fatalf("%+v", got)
	}
	plain := ui.Page{Columns: []ui.Column{{Title: "Team", Width: 9}}, Entries: page.Entries}
	if !reflect.DeepEqual(table.Essential(plain), plain) {
		t.Fatal("a page without essential columns changed")
	}
}
