package request

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func BuildRequest(rootID, id, provider, cwd string, requested taskrequest.TaskConfig, brief []byte, prior *taskspec.PriorSession) (taskspec.TaskRecord, error) {
	budget, err := config.ParseExecutionBudget(requested.Budget)
	if err != nil {
		return taskspec.TaskRecord{}, err
	}
	req := taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, TaskID: id, Provider: provider, Mode: requested.Permission, CanonicalCwd: cwd, RequestedConfig: requested, BudgetNanos: budget.Nanos(), PriorSession: prior, BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	if err = taskspec.NormalizeRequestedConfig(&req); err != nil {
		return taskspec.TaskRecord{}, err
	}
	return req, nil
}
