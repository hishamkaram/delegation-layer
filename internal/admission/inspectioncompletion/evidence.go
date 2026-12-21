// Package inspectioncompletion decides whether frozen inspection completion
// and lifetime evidence satisfy the original admission deadline.
package inspectioncompletion

import (
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// Historical reports whether the saved request predates guardian Wait and
// lacks a lifetime journal. Only then may admission omit termination evidence.
func Historical(binding inspectioncontract.Binding, intent *lifetimerecord.LifetimeIntentRecord, registration *lifetimerecord.LifetimeRegistrationRecord) bool {
	return binding.WorkerExitProof == "" && intent == nil && registration == nil
}

// Validate requires a timely eligible completion. For guarded operations the
// empty-scope termination must independently precede the same deadline.
func Validate(deadline time.Time, result inspectioncontract.ResultRecord, completion inspectioncontract.CompletionRecord, termination *lifetimerecord.LifetimeTerminationRecord, requireTermination bool) error {
	if result.Reason != inspectioncontract.ResultEligible || (requireTermination && termination == nil) {
		return inspectioncontract.ErrAdmissionExpired
	}
	completedAt, err := time.Parse(time.RFC3339Nano, completion.CompletedAt)
	if err != nil {
		return task.ErrEvidenceFault
	}
	if !completedAt.Before(deadline) {
		return inspectioncontract.ErrAdmissionExpired
	}
	if !requireTermination {
		return nil
	}
	terminatedAt, err := time.Parse(time.RFC3339Nano, termination.ObservedAt)
	if err != nil {
		return task.ErrEvidenceFault
	}
	if termination.Cause != lifetimerecord.LifetimeTerminationCompleted || !termination.ScopeEmpty || !terminatedAt.Before(deadline) {
		return inspectioncontract.ErrAdmissionExpired
	}
	return nil
}
