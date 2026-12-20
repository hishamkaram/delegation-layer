package testsupport

import (
	"time"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Request() taskspec.TaskRecord {
	return taskspec.TaskRecord{Provider: agycontract.Provider, Mode: agycontract.Mode, CanonicalCwd: "/workspace with spaces", BudgetNanos: int64(2 * time.Minute), RequestedConfig: taskrequest.TaskConfig{Permission: agycontract.Mode, Budget: "2m0s"}}
}
