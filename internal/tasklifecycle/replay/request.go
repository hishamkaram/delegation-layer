// Package replay compares a retry with the immutable saved dispatch.
package replay

import (
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// MatchesExistingDispatch includes the caller's optional supervisor selection.
func MatchesExistingDispatch(budget, configPath string, request, saved *taskspec.TaskRecord, meta *taskmeta.MetaRecord) bool {
	return sameExistingRequest(budget, request, saved) &&
		(configPath == "" || configPath == meta.SupervisorConfig.ConfigPath)
}

// sameExistingRequest preserves the immutable request recorded by an earlier
// dispatch when a retry omits the budget. Defaults are resolved when a new
// task is admitted, but an omitted retry option must remain idempotent across a
// default change; an explicit budget still has to match exactly.
func sameExistingRequest(requestedBudget string, request, existing *taskspec.TaskRecord) bool {
	if taskspec.CompareRequests(request, existing) {
		return true
	}
	if requestedBudget == "" && request != nil && existing != nil {
		candidate := *request
		candidate.BudgetNanos = existing.BudgetNanos
		candidate.RequestedConfig.Budget = existing.RequestedConfig.Budget
		return taskspec.CompareRequests(&candidate, existing)
	}
	return false
}
