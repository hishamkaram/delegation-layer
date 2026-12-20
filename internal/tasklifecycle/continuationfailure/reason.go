// Package continuationfailure records the step that refused a continuation.
package continuationfailure

import "errors"

// Reason names the predecessor step that refused this
// invocation. It is diagnostic metadata, never retry or session authority.
type Reason string

const (
	PredecessorRecordsUnavailable           Reason = "predecessor_records_unavailable"
	PredecessorEnvironmentUnrecorded        Reason = "predecessor_environment_unrecorded"
	ProfilesUnavailable                     Reason = "continuation_profiles_unavailable"
	PredecessorSessionUnavailable           Reason = "predecessor_session_unavailable"
	ValidationFailed                        Reason = "continuation_validation_failed"
	PredecessorObservationFailed            Reason = "predecessor_observation_failed"
	PredecessorReconciliationFailed         Reason = "predecessor_reconciliation_failed"
	PredecessorSubmissionUnavailable        Reason = "predecessor_submission_unavailable"
	PredecessorRunnerLeaseObservationFailed Reason = "predecessor_runner_lease_observation_failed"
	PredecessorRunnerLeaseBusy              Reason = "predecessor_runner_lease_busy"
	PredecessorOutcomeUnavailable           Reason = "predecessor_outcome_unavailable"
	PredecessorSessionHandoffFailed         Reason = "predecessor_session_handoff_failed"
)

// continuationStepError adds invocation-local provenance without adding a
// sentinel or changing the original cause graph or its public classification.
type continuationStepError struct {
	reason Reason
	cause  error
}

func (e *continuationStepError) Error() string { return e.cause.Error() }
func (e *continuationStepError) Unwrap() error { return e.cause }

// WithReason attaches a step without replacing more specific provenance.
func WithReason(reason Reason, err error) error {
	if err == nil {
		return nil
	}
	var existing *continuationStepError
	if errors.As(err, &existing) {
		return err
	}
	return &continuationStepError{reason: reason, cause: err}
}

// ReasonOf reads source-owned diagnostic provenance. A caller must
// still classify the complete error; this does not soften joined faults.
func ReasonOf(err error) Reason {
	var failure *continuationStepError
	if errors.As(err, &failure) {
		return failure.reason
	}
	return ""
}
