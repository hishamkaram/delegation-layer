package requestfixture

import (
	"strings"
	"time"

	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Request() taskspec.TaskRecord {
	return taskspec.TaskRecord{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), Provider: ccrcontract.Provider, Mode: "read-only", CanonicalCwd: "/workspace", BriefLength: 20, BudgetNanos: int64(time.Minute), RequestedConfig: taskrequest.TaskConfig{Model: "local-model", Permission: "read-only"}}
}
