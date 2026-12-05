package app

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// SupervisorUpgradeClientFailure is a path-free view of local client evidence.
type SupervisorUpgradeClientFailure struct {
	Phase          string `json:"phase"`
	Step           string `json:"step"`
	Cause          string `json:"cause"`
	OutcomeUnknown bool   `json:"outcome_unknown"`
}

func supervisorUpgradeClientFailures(cause error) []SupervisorUpgradeClientFailure {
	var result []SupervisorUpgradeClientFailure
	// Visit every branch: a single errors.As on a join would lose cleanup.
	task.AnyErrorNode(cause, func(node error) bool {
		var failure *infrastructure.UpgradeClientFailureError
		if errors.As(node, &failure) && failure != nil {
			entry := SupervisorUpgradeClientFailure{Phase: string(failure.Phase), Step: string(failure.Step), Cause: failure.CauseCategory(), OutcomeUnknown: failure.OutcomeUnknown}
			if !slices.Contains(result, entry) {
				result = append(result, entry)
			}
		}
		return false
	})
	return result
}

func attachSupervisorUpgradePrecontactFailure(result *commandResult) {
	if result.err == nil || result.response.SupervisorControl == nil || len(result.response.SupervisorControl.ClientFailures) != 0 {
		return
	}
	cause := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientRecords, false, result.err)
	result.response.SupervisorControl.ClientFailures = supervisorUpgradeClientFailures(cause)
}

func appendSupervisorUpgradeClientFailures(control *SupervisorControlResponse, cause error) {
	for _, entry := range supervisorUpgradeClientFailures(cause) {
		if !slices.Contains(control.ClientFailures, entry) {
			control.ClientFailures = append(control.ClientFailures, entry)
		}
	}
}
