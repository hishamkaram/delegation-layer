package preflight_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestPreflightReviewTargetArguments(t *testing.T) {
	a, err := commandparser.ParseArguments([]string{
		"preflight", "--budget", "1m", "--provider", "codex:review", "--cwd", "/workspace",
		"--review-target", "uncommitted",
	})
	if err != nil || a.Config.ReviewTarget == nil || a.Config.ReviewTarget.Kind != "uncommitted" {
		t.Fatalf("preflight review target parsed as %+v: %v", a.Config.ReviewTarget, err)
	}
	if _, err := commandparser.ParseArguments([]string{
		"preflight", "--budget", "1m", "--provider", "codex:review", "--cwd", "/workspace",
		"--review-target", "base:",
	}); err == nil {
		t.Fatal("invalid preflight review target was accepted")
	}
}
