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
	if !sameExistingRequest("", &current, existing) {
		t.Fatal("omitted retry budget did not preserve the existing request")
	}
	if sameExistingRequest("1h", &current, existing) {
		t.Fatal("explicit retry budget bypassed immutable request comparison")
	}
}
