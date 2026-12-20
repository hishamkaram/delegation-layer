package profilefixture

import (
	"time"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Request() taskspec.TaskRecord {
	return taskspec.TaskRecord{
		TaskID: "0123456789abcdef0123456789abcdef", Provider: cxcontract.Provider, Mode: cxcontract.Mode,
		CanonicalCwd: "/workspace with spaces", BriefLength: 12, BudgetNanos: int64(120 * time.Second),
		RequestedConfig: taskrequest.TaskConfig{Permission: cxcontract.Mode, Effort: "default", Budget: "2m0s"},
	}
}
