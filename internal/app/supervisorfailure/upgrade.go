package supervisorfailure

import (
	"errors"
	"slices"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ClientFailure is a path-free view of local client evidence.
type ClientFailure struct {
	Phase          string `json:"phase"`
	Step           string `json:"step"`
	Cause          string `json:"cause"`
	OutcomeUnknown bool   `json:"outcome_unknown"`
}

func UpgradeClientFailures(cause error) []ClientFailure {
	var result []ClientFailure
	// Visit every branch: a single errors.As on a join would lose cleanup.
	prooferr.AnyErrorNode(cause, func(node error) bool {
		var failure *infraupgrade.UpgradeClientFailureError
		if errors.As(node, &failure) && failure != nil {
			entry := ClientFailure{Phase: string(failure.Phase), Step: string(failure.Step), Cause: failure.CauseCategory(), OutcomeUnknown: failure.OutcomeUnknown}
			if !slices.Contains(result, entry) {
				result = append(result, entry)
			}
		}
		return false
	})
	return result
}
