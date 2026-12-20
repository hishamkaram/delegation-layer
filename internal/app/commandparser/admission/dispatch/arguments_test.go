package dispatch_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func TestDispatchExplicitBudgetAndLiteralValues(t *testing.T) {
	a, err := commandparser.ParseArguments([]string{
		"dispatch", "--budget", "unlimited", "--provider", "codex:exec", "--brief", "brief ; $(inert).md",
		"--cwd", "/workspace ' ; literal", "--model", "--literal-model", "--json",
	})
	if err != nil {
		t.Fatal(err)
	}
	budget, err := config.ParseExecutionBudget(a.Config.Budget)
	if err != nil {
		t.Fatal(err)
	}
	if !budget.Unlimited() || a.Config.Permission != "read-only" || a.Watch != 0 {
		t.Fatalf("explicit budget or independent watch default changed: %+v", a)
	}
	if a.Brief != "brief ; $(inert).md" || a.Cwd != "/workspace ' ; literal" || a.Config.Model != "--literal-model" {
		t.Fatalf("argument reparsed: %+v", a)
	}
}

func TestDispatchReviewTargetArguments(t *testing.T) {
	for _, test := range []struct {
		value string
		kind  string
		ref   string
	}{
		{value: "uncommitted", kind: "uncommitted"},
		{value: "base:main", kind: "base", ref: "main"},
		{value: "commit:0123456789abcdef", kind: "commit", ref: "0123456789abcdef"},
	} {
		a, err := commandparser.ParseArguments([]string{
			"dispatch", "--budget", "1m", "--provider", "codex:review", "--brief", "/brief", "--cwd", "/workspace",
			"--review-target", test.value,
		})
		if err != nil || a.Config.ReviewTarget == nil || a.Config.ReviewTarget.Kind != test.kind || a.Config.ReviewTarget.Value != test.ref {
			t.Fatalf("review target %q parsed as %+v: %v", test.value, a.Config.ReviewTarget, err)
		}
	}
	for _, value := range []string{"base:", "commit:", "uncommitted:value", "branch:main", "main"} {
		if _, err := commandparser.ParseArguments([]string{
			"dispatch", "--budget", "1m", "--provider", "codex:review", "--brief", "/brief", "--cwd", "/workspace",
			"--review-target", value,
		}); err == nil {
			t.Fatalf("invalid review target %q was accepted", value)
		}
	}
}
