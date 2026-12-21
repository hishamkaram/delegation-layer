package spec_test

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/specfixture"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestTaskConfigurationBoundary(t *testing.T) {
	valid := specfixture.New(t)
	if err := taskspec.ValidateTaskRecord(&valid); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(*taskspec.TaskRecord)
	}{
		{"provider", func(r *taskspec.TaskRecord) { r.Provider = "unknown" }},
		{"mode", func(r *taskspec.TaskRecord) { r.Mode = "unrestricted" }},
		{"permission", func(r *taskspec.TaskRecord) { r.RequestedConfig.Permission = "workspace-write" }},
		{"missing-budget", func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "" }},
		{"invalid-budget", func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "not-duration" }},
		{"budget-mismatch", func(r *taskspec.TaskRecord) { r.BudgetNanos *= 2 }},
		{"unnormalized-budget", func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "1000ms" }},
		{"relative-cwd", func(r *taskspec.TaskRecord) { r.CanonicalCwd = "missing" }},
		{"unclean-cwd", func(r *taskspec.TaskRecord) { r.CanonicalCwd = valid.CanonicalCwd + "/../workspace" }},
		{"nul-cwd", func(r *taskspec.TaskRecord) { r.CanonicalCwd = valid.CanonicalCwd + "\x00" }},
		{"invalid-prior", func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: r.Provider, ConversationID: "known", PredecessorTaskID: r.TaskID}
		}},
		{"oversized-brief", func(r *taskspec.TaskRecord) { r.BriefLength = task.MaxBriefSize + 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := valid
			tc.mutate(&r)
			if err := taskspec.ValidateTaskRecord(&r); err == nil {
				t.Fatal("invalid requested config accepted")
			}
		})
	}
}

func TestNormalizeRequestedConfig(t *testing.T) {
	valid := specfixture.New(t)
	input := valid
	input.Mode = ""
	input.RequestedConfig = taskrequest.TaskConfig{Budget: "30m"}
	input.BudgetNanos = 0
	if err := taskspec.NormalizeRequestedConfig(&input); err != nil {
		t.Fatal(err)
	}
	if input.CanonicalCwd != valid.CanonicalCwd || input.Mode != config.ModeReadOnly || input.BudgetNanos != int64(30*time.Minute) || input.RequestedConfig.Budget != "30m0s" {
		t.Fatalf("not normalized: %+v", input)
	}
	if err := taskspec.ValidateTaskRecord(&input); err != nil {
		t.Fatal(err)
	}
	// New requests have no implicit budget, for Codex review or otherwise.
	for _, provider := range []string{valid.Provider, config.ProviderCodexReview} {
		omitted := specfixture.New(t)
		omitted.Provider = provider
		omitted.RequestedConfig = taskrequest.TaskConfig{Permission: config.ModeReadOnly}
		omitted.BudgetNanos = 0
		before := omitted
		if err := taskspec.NormalizeRequestedConfig(&omitted); !errors.Is(err, policy.ErrBudgetRequired) {
			t.Fatalf("%s omitted budget error = %v, want ErrBudgetRequired", provider, err)
		}
		if !taskspec.CompareRequests(&omitted, &before) {
			t.Fatalf("%s failed normalization supplied a default: %+v", provider, omitted)
		}
	}
	input = valid
	input.RequestedConfig.Budget = "2s"
	before := input
	if err := taskspec.NormalizeRequestedConfig(&input); err == nil {
		t.Fatal("budget mismatch normalized away")
	}
	if input != before {
		t.Fatal("failed normalization altered the saved request")
	}
}

// A legacy record carrying only budget_nanos is an explicit finite budget and
// normalizes to its canonical text; it is not an omitted budget.
func TestNormalizeRequestedConfigKeepsLegacyNanosOnlyBudget(t *testing.T) {
	legacy := specfixture.New(t)
	legacy.RequestedConfig.Budget = ""
	legacy.BudgetNanos = int64(90 * time.Second)
	if err := taskspec.NormalizeRequestedConfig(&legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.RequestedConfig.Budget != "1m30s" || legacy.BudgetNanos != int64(90*time.Second) {
		t.Fatalf("legacy nanos-only budget normalized to %q/%d", legacy.RequestedConfig.Budget, legacy.BudgetNanos)
	}
	if err := taskspec.ValidateTaskRecord(&legacy); err != nil {
		t.Fatal(err)
	}
	negative := specfixture.New(t)
	negative.RequestedConfig.Budget = ""
	negative.BudgetNanos = -1
	if err := taskspec.NormalizeRequestedConfig(&negative); !errors.Is(err, policy.ErrBudgetRequired) {
		t.Fatalf("negative nanos-only budget error = %v, want ErrBudgetRequired", err)
	}
}
