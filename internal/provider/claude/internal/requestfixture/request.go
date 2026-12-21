package requestfixture

import (
	"time"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Request() taskspec.TaskRecord {
	return taskspec.TaskRecord{
		RootID: "fedcba9876543210fedcba9876543210", TaskID: "0123456789abcdef0123456789abcdef",
		Provider: clcontract.Provider, Mode: clcontract.Mode, CanonicalCwd: "/workspace with spaces",
		BriefLength: 12, BudgetNanos: int64(120 * time.Second),
		RequestedConfig: taskrequest.TaskConfig{Permission: clcontract.Mode, Effort: "default", Budget: "2m0s"},
	}
}
