package teamintent

import (
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

func SameTarget(requested, saved taskteam.TeamTarget) bool {
	if requested.MemberID != saved.MemberID || requested.Team.Scope != saved.Team.Scope || requested.Team.TeamID != saved.Team.TeamID {
		return false
	}
	if requested.CatalogID != "" && requested.CatalogID != saved.CatalogID {
		return false
	}
	return requested.Team.Project == nil || reflect.DeepEqual(requested.Team.Project, saved.Team.Project)
}

// Compare checks a retry's options against a saved Team task. An omitted
// option accepts what was saved. The interaction mode is compared with the
// task's settled mode, because the saved intent holds only the raw option.
func Compare(requested taskteam.TeamIntent, interactionOmitted bool, old *taskspec.TaskRecord) error {
	savedBudget, err := old.ExecutionBudget()
	if err != nil {
		return err
	}
	saved := old.Team.Intent
	if requested.Config.Budget != "" {
		budget, err := policy.ParseExecutionBudget(requested.Config.Budget)
		if err != nil {
			return err
		}
		if budget != savedBudget {
			return task.ErrRequestConflict
		}
	}
	requested.Config.Budget, saved.Config.Budget = "", ""
	if !interactionmode.Accepts(requested.Config.Interactive, interactionOmitted, old.RequestedConfig.Interactive) {
		return task.ErrRequestConflict
	}
	requested.Config.Interactive, saved.Config.Interactive = false, false
	for _, intent := range []*taskteam.TeamIntent{&requested, &saved} {
		// Reuse task admission's duration and budget rules. Caller intent keeps
		// omission distinct, while equivalent explicit durations compare equal.
		normalized := taskspec.TaskRecord{
			Provider: old.Provider, BudgetNanos: savedBudget.Nanos(),
			RequestedConfig: taskrequest.TaskConfig{Budget: savedBudget.String(), NativeTimeout: intent.Config.NativeTimeout},
		}
		if err := taskspec.NormalizeRequestedConfig(&normalized); err != nil {
			return err
		}
		intent.Config.NativeTimeout = normalized.RequestedConfig.NativeTimeout
	}
	// Permission omission has the existing read-only meaning. Unlike Member
	// defaults, this constant does not change when the catalog is edited.
	if requested.Config.Permission == "" {
		requested.Config.Permission = config.ModeReadOnly
	}
	if saved.Config.Permission == "" {
		saved.Config.Permission = config.ModeReadOnly
	}
	if !reflect.DeepEqual(requested, saved) {
		return task.ErrRequestConflict
	}
	return nil
}

// Rebase validates original intent and non-default identity before
// adopting a concurrently persisted winner. It never changes the stored record.
func Rebase(candidate *taskspec.TaskRecord, interactionOmitted bool, old *taskspec.TaskRecord) error {
	if candidate.Team == nil || old == nil || old.Team == nil ||
		!SameTarget(candidate.Team.Target, old.Team.Target) ||
		candidate.CanonicalCwd != old.CanonicalCwd || candidate.BriefSHA256 != old.BriefSHA256 ||
		candidate.BriefLength != old.BriefLength || !reflect.DeepEqual(candidate.Workspace, old.Workspace) ||
		!reflect.DeepEqual(candidate.PriorSession, old.PriorSession) {
		return task.ErrRequestConflict
	}
	requested := candidate.Team.Intent
	requested.Config.Interactive = candidate.RequestedConfig.Interactive
	if err := Compare(requested, interactionOmitted, old); err != nil {
		return err
	}
	*candidate = *old
	candidate.Team = old.Team.Clone()
	return nil
}
