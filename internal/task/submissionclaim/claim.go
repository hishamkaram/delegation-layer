// Package submissionclaim decides when a lost claim permits reconciliation.
package submissionclaim

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// CleanLoss reports whether the claim was lost to another submitter
// and the whole attempt failed for that reason alone. A cleanup owner can
// retain responsibility even when it unwraps to the claim error.
func CleanLoss(claimErr, submitErr error) bool {
	for _, err := range []error{claimErr, submitErr} {
		if !prooferr.DecisionIs(err, task.ErrAlreadySubmitted) || prooferr.HasCleanup(err) || errors.Is(err, task.ErrStageCleanup) {
			return false
		}
		if !prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.DecisionIs(cause, task.ErrAlreadySubmitted) }) {
			return false
		}
	}
	return true
}
