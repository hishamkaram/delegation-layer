package tabs

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/internal/framefixture"
)

func TestTabsRemainRecognizableWithoutColor(t *testing.T) {
	names := []string{"Tasks", "Teams", "Schedules", "System"}
	output := Tabs(names, 2, 38)
	plain := ansi.Strip(output)
	if plain != "1 Tasks 2 Teams [3 Schedules] 4 System" {
		t.Fatalf("tabs lost navigation or selected marker: %q", plain)
	}
	framefixture.AssertFits(t, plain, 38, 1)
}
