package replay

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestSameExistingRequestPreservesOmittedBudgetAcrossDefaultChanges(t *testing.T) {
	briefSHA := taskdigest.ComputeSHA256([]byte("brief"))
	existing := &taskspec.TaskRecord{
		Provider:        config.ProviderCodexReview,
		Mode:            config.ModeReadOnly,
		CanonicalCwd:    "/workspace",
		RequestedConfig: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "30m0s"},
		BudgetNanos:     int64(30 * time.Minute),
		BriefSHA256:     briefSHA,
		BriefLength:     5,
	}
	current := *existing
	current.RequestedConfig.Budget = "1h0m0s"
	current.BudgetNanos = int64(time.Hour)
	if !sameExistingRequest("", false, &current, existing) {
		t.Fatal("omitted retry budget did not preserve the existing request")
	}
	if sameExistingRequest("1h", false, &current, existing) {
		t.Fatal("explicit retry budget bypassed immutable request comparison")
	}
}

func TestSameExistingRequestForgivesOnlyAnOmittedMode(t *testing.T) {
	for _, saved := range []bool{false, true} {
		existing := &taskspec.TaskRecord{RequestedConfig: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m", Interactive: saved}}
		current := *existing
		current.RequestedConfig.Interactive = !saved
		if !sameExistingRequest("1m", true, &current, existing) {
			t.Errorf("saved interactive=%t: omitted mode did not preserve the existing request", saved)
		}
		if sameExistingRequest("1m", false, &current, existing) {
			t.Errorf("saved interactive=%t: explicit mode bypassed immutable request comparison", saved)
		}
		if current.RequestedConfig.Interactive == saved {
			t.Errorf("saved interactive=%t: comparison changed the caller's request", saved)
		}
	}
}
