package workspaceview

import (
	"fmt"
	"strings"

	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

// Support describes core behavior; it makes no authentication
// or provider-native containment claim.
type Support struct {
	Isolation         []string `json:"isolation"`
	Source            string   `json:"source"`
	Capture           string   `json:"capture"`
	DefaultBudget     string   `json:"default_budget"`
	CheckoutRetention string   `json:"checkout_retention"`
	EvidenceRetention string   `json:"evidence_retention"`
}

func Capabilities() *Support {
	return &Support{Isolation: []string{"git-worktree"}, Source: "committed-base", Capture: "git-content", DefaultBudget: workspace.DefaultBudget.String(), CheckoutRetention: "explicit-release", EvidenceRetention: "explicit-forget"}
}

func ListSummary(description workspacedescription.Description) workspacedescription.Description {
	return workspacedescription.Description{ID: description.ID, Isolation: description.Isolation, State: description.State, HeldByTaskID: description.HeldByTaskID, BaseOID: description.BaseOID, SourceChangesExcluded: description.SourceChangesExcluded, EvidenceState: description.EvidenceState, NextAction: description.NextAction}
}

func WriteHuman(output *strings.Builder, item *workspacedescription.Description, entries []workspacedescription.Description, cursor string) {
	if item != nil {
		writeHumanWorkspace(output, *item)
	}
	for _, item := range entries {
		writeHumanWorkspace(output, item)
	}
	if cursor != "" {
		fmt.Fprintf(output, "workspace_cursor=%s\n", cursor)
	}
}

func writeHumanWorkspace(output *strings.Builder, workspace workspacedescription.Description) {
	fmt.Fprintf(output, "workspace=%s state=%s evidence=%s", workspace.ID, workspace.State, workspace.EvidenceState)
	if workspace.HeldByTaskID != "" {
		fmt.Fprintf(output, " held_by_task=%s", workspace.HeldByTaskID)
	}
	if workspace.CanonicalCwd != "" {
		fmt.Fprintf(output, " cwd=%q", workspace.CanonicalCwd)
	}
	if workspace.OperationID != "" {
		fmt.Fprintf(output, " operation=%s", workspace.OperationID)
	}
	if workspace.NextAction != "" {
		fmt.Fprintf(output, " next_action=%s", workspace.NextAction)
	}
	output.WriteByte('\n')
}
