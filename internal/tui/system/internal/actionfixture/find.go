package actionfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Find(t *testing.T, actions []ui.Action, id string) ui.Action {
	t.Helper()
	for _, action := range actions {
		if action.ID == id {
			return action
		}
	}
	t.Fatalf("control %s missing", id)
	return ui.Action{}
}
