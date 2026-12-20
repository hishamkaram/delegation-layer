package form

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestAdvancedFieldsStayEditableWithoutChangingHiddenDefaults(t *testing.T) {
	f := New(ui.Action{Fields: []ui.Field{
		{Label: "Provider", Value: "exact", Apply: func(a *app.Arguments, s string) error { a.Provider = s; return nil }},
		{Label: "Model", Value: "exact-model", Advanced: true, Apply: func(a *app.Arguments, s string) error { a.Config.Model = s; return nil }},
	}})
	f.move(1)
	if f.focus != 0 {
		t.Fatal("Tab entered hidden field")
	}
	if !f.prepare() || f.prepared.Config.Model != "exact-model" {
		t.Fatal("hidden default lost")
	}
	f.preview = false
	f.toggleAdvanced()
	f.move(1)
	if f.focus != 1 {
		t.Fatal("advanced field unreachable")
	}
}
