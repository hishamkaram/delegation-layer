package formfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Prepare(t *testing.T, action ui.Action, edits map[string]string) app.Arguments {
	t.Helper()
	values := Defaults(action.Fields)
	for i, field := range action.Fields {
		if value, found := edits[field.Label]; found {
			values[i] = value
			delete(edits, field.Label)
		}
	}
	if len(edits) != 0 {
		t.Fatalf("unknown form edits: %v", edits)
	}
	a, err := action.Prepare(values)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
