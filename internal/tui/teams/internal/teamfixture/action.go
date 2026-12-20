package teamfixture

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Action(t *testing.T, section ui.Section, page ui.Page, id string) ui.Action {
	t.Helper()
	for _, action := range slices.Concat(section.Actions, page.Actions) {
		if action.ID == id {
			return action
		}
	}
	t.Fatalf("action %s unavailable", id)
	return ui.Action{}
}
