package workspaceview_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceview"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
)

func TestListAndHumanOutputNameTheHolderOfABusyWorkspace(t *testing.T) {
	holder := strings.Repeat("7", 32)
	listed := workspaceview.ListSummary(workspacedescription.Description{ID: "w", State: "busy", HeldByTaskID: holder})
	if listed.HeldByTaskID != holder {
		t.Fatalf("list summary = %+v; want holder %s", listed, holder)
	}
	var output strings.Builder
	workspaceview.WriteHuman(&output, nil, []workspacedescription.Description{listed, {ID: "v", State: "retained"}}, "")
	lines := strings.Split(output.String(), "\n")
	if !strings.Contains(lines[0], " held_by_task="+holder) || strings.Contains(lines[1], "held_by_task") {
		t.Fatalf("human output = %q; want the holder on the busy workspace only", output.String())
	}
}
