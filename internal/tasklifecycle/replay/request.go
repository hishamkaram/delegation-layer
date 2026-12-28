// Package replay compares a retry with the immutable saved dispatch.
package replay

import (
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// MatchesExistingDispatch includes the caller's optional supervisor selection.
func MatchesExistingDispatch(budget string, interactionOmitted bool, configPath string, request, saved *taskspec.TaskRecord, meta *taskmeta.MetaRecord) bool {
	return sameExistingRequest(budget, interactionOmitted, request, saved) &&
		(configPath == "" || configPath == meta.SupervisorConfig.ConfigPath)
}

// sameExistingRequest preserves the immutable request recorded by an earlier
// dispatch when a retry omits the budget or the interaction mode. Defaults are
// resolved when a new task is admitted, but an omitted retry option must remain
// idempotent across a default change; an explicit one still has to match exactly.
func sameExistingRequest(requestedBudget string, interactionOmitted bool, request, existing *taskspec.TaskRecord) bool {
	if request == nil || existing == nil {
		return taskspec.CompareRequests(request, existing)
	}
	candidate := *request
	if requestedBudget == "" {
		candidate.BudgetNanos = existing.BudgetNanos
		candidate.RequestedConfig.Budget = existing.RequestedConfig.Budget
	}
	if interactionOmitted {
		candidate.RequestedConfig.Interactive = existing.RequestedConfig.Interactive
	}
	return taskspec.CompareRequests(&candidate, existing)
}
