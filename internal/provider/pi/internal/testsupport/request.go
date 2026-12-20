package testsupport

import (
	"time"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	RootID = "fedcba9876543210fedcba9876543210"
	TaskID = "0123456789abcdef0123456789abcdef"
	UUID   = "123e4567-e89b-12d3-a456-426614174000"
)

func Request(mode string) taskspec.TaskRecord {
	return taskspec.TaskRecord{
		RootID: RootID, TaskID: TaskID, Provider: picontract.Provider, Mode: mode, CanonicalCwd: "/workspace",
		BriefLength: 4, BudgetNanos: int64(time.Minute),
		RequestedConfig: taskrequest.TaskConfig{Permission: mode, Effort: "default", Budget: "1m0s"},
	}
}
