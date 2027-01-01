package successorrequest

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/config"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

// ContinuationConfig applies a continuation's overrides to its predecessor's
// options. An omitted override keeps the predecessor's value.
func ContinuationConfig(requested, overrides taskrequest.TaskConfig, interactionOmitted bool) taskrequest.TaskConfig {
	requested.PermissionIntent = requested.ClonePermissionIntent()
	requested.Interactive = interactionmode.Settle(overrides.Interactive, interactionOmitted, requested.Interactive)
	if requested.Interactive {
		// Only an ordinary turn has a native timeout, and a continuation cannot
		// clear an inherited one. The new budget limits the turn.
		requested.NativeTimeout = ""
	}
	if overrides.OutputSilenceTimeout != "" {
		requested.OutputSilenceTimeout = overrides.OutputSilenceTimeout
	}
	requested.Budget = overrides.Budget
	if overrides.Model != "" {
		requested.Model = overrides.Model
	}
	if overrides.Effort != "" {
		requested.Effort = overrides.Effort
	}
	if overrides.Budget == "" || requested.NativeTimeout == "" {
		return requested
	}
	budget, err := config.ParseExecutionBudget(requested.Budget)
	if err != nil {
		return requested
	}
	nativeTimeout, err := time.ParseDuration(requested.NativeTimeout)
	if err == nil && !budget.Encloses(nativeTimeout) {
		requested.NativeTimeout = budget.String()
	}
	return requested
}

func ValidateContinuationEnvironment(meta *taskmeta.MetaRecord) error {
	if meta == nil || (!meta.EnvironmentRecorded && len(meta.Environment) == 0) {
		return errors.New("continuation unavailable: predecessor launch environment is not recorded")
	}
	return nil
}
