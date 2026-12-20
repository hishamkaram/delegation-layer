package spec

import (
	"testing"

	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
)

func TestCompareRequests(t *testing.T) {
	reqA := &TaskRecord{
		SchemaVersion: 1,
		RootID:        "root1",
		TaskID:        "task1",
		Provider:      "antigravity:print",
		Mode:          "workspace-write",
		CanonicalCwd:  "/workspace",
		BudgetNanos:   60000000000,
		BriefSHA256:   "hash1",
		BriefLength:   100,
		RequestedConfig: taskrequest.TaskConfig{
			Model: "model1",
		},
	}
	reqB := &TaskRecord{
		SchemaVersion: 1,
		RootID:        "root1",
		TaskID:        "task1",
		Provider:      "antigravity:print",
		Mode:          "workspace-write",
		CanonicalCwd:  "/workspace",
		BudgetNanos:   60000000000,
		BriefSHA256:   "hash1",
		BriefLength:   100,
		RequestedConfig: taskrequest.TaskConfig{
			Model: "model1",
		},
	}
	if !CompareRequests(reqA, reqB) {
		t.Errorf("expected identical requests to compare equal")
	}

	reviewTarget := &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"}
	reqA.RequestedConfig.ReviewTarget = reviewTarget
	reqB.RequestedConfig.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"}
	if !CompareRequests(reqA, reqB) {
		t.Errorf("expected equal review targets to compare equal")
	}
	reqB.RequestedConfig.ReviewTarget.Value = "release"
	if CompareRequests(reqA, reqB) {
		t.Errorf("expected different review targets to compare unequal")
	}

	reqDifferentBudget := *reqA
	reqDifferentBudget.BudgetNanos = 120000000000
	if CompareRequests(reqA, &reqDifferentBudget) {
		t.Errorf("expected different budget to compare unequal")
	}

	reqDifferentCwd := *reqA
	reqDifferentCwd.CanonicalCwd = "/other"
	if CompareRequests(reqA, &reqDifferentCwd) {
		t.Errorf("expected different cwd to compare unequal")
	}
}
