// Package priorhandoff releases a predecessor only on the evidence for its termination path.
package priorhandoff

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/leaseprobe"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
)

var errPredecessorOutcomeUnavailable = errors.New("predecessor has no authoritative terminal outcome")

// MissingOutcome reports that neither terminal nor interrupted handoff was possible.
func MissingOutcome() error {
	return continuationfailure.WithReason(continuationfailure.PredecessorOutcomeUnavailable, errPredecessorOutcomeUnavailable)
}

// ReleaseTerminal checks the accepted winner before releasing a session claim.
func ReleaseTerminal(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, inspection *taskfacts.TaskInspection) error {
	if inspection == nil || !inspection.Terminal() || inspection.Outcome == nil {
		return MissingOutcome()
	}
	return continuationfailure.WithReason(continuationfailure.PredecessorSessionHandoffFailed, handoff.ReleaseContext(ctx, td, req, inspection.Outcome))
}

// ReleaseInterrupted releases a predecessor whose provider turn ended
// without an authoritative outcome. Only a terminated budget stop or a
// closure-proven interruption is handoff proof, and the runner lease must be
// released. The proof is read durable: it admits a successor, and a
// first-turn predecessor owns no session claim whose release would prove it.
func ReleaseInterrupted(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord) (bool, error) {
	records, err := td.ReadDurableStopRecordsContext(ctx)
	if err != nil {
		return false, continuationfailure.WithReason(continuationfailure.PredecessorObservationFailed, err)
	}
	budget := resumption.HasTerminatedBudgetStop(records)
	if !budget {
		interrupted, interruptionErr := provenClosureInterruption(ctx, td)
		if interruptionErr != nil || !interrupted {
			return false, continuationfailure.WithReason(continuationfailure.PredecessorObservationFailed, interruptionErr)
		}
	}
	if err = leaseprobe.RequireRunnerLeaseRelease(ctx, td); err != nil {
		return false, err
	}
	if req.PriorSession == nil {
		return true, nil
	}
	var releaseErr error
	if budget {
		releaseErr = td.ReleaseSessionAfterTimeoutContext(ctx, req.Provider, req.PriorSession.ConversationID)
	} else {
		releaseErr = td.ReleaseSessionAfterLifetimeClosureContext(ctx, req.Provider, req.PriorSession.ConversationID)
	}
	// The predecessor is handed off only once its session release succeeds.
	return releaseErr == nil, continuationfailure.WithReason(continuationfailure.PredecessorSessionHandoffFailed, releaseErr)
}

// provenClosureInterruption applies the same rule for a caller that admits a
// successor on it, so the closure it rests on is proven durable.
func provenClosureInterruption(ctx context.Context, td *taskdir.TaskDir) (bool, error) {
	if _, err := guardianclosure.ReadDurableClosureProof(ctx, td); err != nil {
		if errors.Is(err, guardianclosure.ErrProofPending) {
			return false, nil
		}
		return false, err
	}
	// Publication can win between the initial inspection and closure.
	inspection, err := td.InspectPublicationContext(ctx)
	return err == nil && !inspection.HasPublication(), err
}
