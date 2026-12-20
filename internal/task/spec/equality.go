package spec

import (
	"reflect"

	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

// CompareRequests compares two TaskRecord requests for semantic equality,
// including canonical cwd, provider, mode, requested config, budget, brief digest/length,
// and prior session, while ignoring incidental fields.
func CompareRequests(a, b *TaskRecord) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Provider != b.Provider ||
		a.Mode != b.Mode ||
		a.CanonicalCwd != b.CanonicalCwd ||
		a.BudgetNanos != b.BudgetNanos ||
		a.BriefSHA256 != b.BriefSHA256 ||
		a.BriefLength != b.BriefLength {
		return false
	}
	if !reflect.DeepEqual(a.RequestedConfig, b.RequestedConfig) {
		return false
	}
	if !reflect.DeepEqual(a.Origin, b.Origin) || !reflect.DeepEqual(a.ConnectorContext, b.ConnectorContext) {
		return false
	}
	if !reflect.DeepEqual(a.Remote, b.Remote) {
		return false
	}
	if !reflect.DeepEqual(a.Team, b.Team) {
		return false
	}
	if !taskworkspace.Same(a.Workspace, b.Workspace) {
		return false
	}
	return reflect.DeepEqual(a.PriorSession, b.PriorSession)
}
