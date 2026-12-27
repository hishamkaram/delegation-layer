package scheduleresult

import (
	"context"
	"time"

	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	taskreadiness "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"

	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// Read derives one occurrence's result from the task's records.
func Read(ctx context.Context, reader *taskdir.ReadOnlyStore, o scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
	result := scheduleoccurrence.ResultFact{TaskID: o.TaskID, ObservedAt: time.Now().UTC(), Verdict: "unknown"}
	facts, observation, err := taskreadiness.ReadPassiveTaskObservation(ctx, reader, o.TaskID)
	if err != nil {
		return result, err
	}
	fact := Grade(o, facts, observation, time.Now().UTC())
	if facts.Exists && fact.Verdict != "unknown" {
		// The scheduler stores this verdict and never reads the task for it
		// again, so the records it was derived from are proven durable first.
		if err = reader.ProveTaskRecordsContext(ctx, o.TaskID); err != nil {
			return result, err
		}
	}
	return fact, nil
}

// Grade selects a candidate from observed facts. Only Read proves the records for storage.
func Grade(o scheduleoccurrence.Occurrence, facts taskfacts.TaskEvidence, observation taskreadiness.PassiveTaskObservation, observedAt time.Time) scheduleoccurrence.ResultFact {
	result := scheduleoccurrence.ResultFact{TaskID: o.TaskID, ObservedAt: observedAt, Verdict: "unknown"}
	if !facts.Exists {
		if o.Release != nil && o.Release.Kind == scheduleoccurrence.ReleaseNotCreated {
			result.Verdict = "not_created"
			result.Code = "admission_failed"
			if o.Attempt != nil {
				result.Code = o.Attempt.Code
			}
		}
		return result
	}
	if facts.Inspection != nil && facts.Inspection.Outcome != nil {
		outcome := facts.Inspection.Outcome
		result.OutcomeSHA256 = facts.OutcomeSHA256
		if observation.Publication == task.PublicationCommitted {
			result.Verdict = "committed"
			return result
		}
		result.Verdict = "rejected"
		result.Code = rejectionCode(outcome, o.Attempt)
		if result.Code == "provider_quota_exhausted" && outcome.Quota != nil {
			result.QuotaNotBefore = quotaReset(outcome.Quota.NotBefore)
		}

		return result
	}
	switch observation.Readiness {
	case taskreadiness.PassiveNeverStarted:
		result.Verdict = "not_created"
		result.Code = "task_not_started"
	case taskreadiness.PassiveClosedWithoutOutcome:
		result.Verdict = "closed_without_outcome"
		result.Code = observation.FailureCode
		if result.Code == "" {
			result.Code = "closed_without_outcome"
		}
	case taskreadiness.PassivePending, taskreadiness.PassiveCollectRequired, taskreadiness.PassivePublished:
	}
	return result
}

// Provider timestamps may be valid RFC3339 but outside the scheduler's signed
// nanosecond domain. Advice is optional: retain the quota diagnostic and omit
// the hold instead of faulting the scheduler for an absurd reset.
func quotaReset(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || scheduleinstant.ValidateInstant("quota reset", parsed) != nil {
		return time.Time{}
	}
	return parsed
}

// rejectionCode attributes a rejected outcome. Quota and authentication causes
// win wherever they are listed; otherwise the first diagnostic is the cause,
// because every provider explains the rejection before it adds warnings.
func rejectionCode(outcome *taskoutcome.OutcomeRecord, attempt *scheduleoccurrence.AttemptFailure) string {
	for _, diagnostic := range outcome.Diagnostics {
		if diagnostic.Code == "provider_quota_exhausted" {
			return scheduleoccurrence.EffectiveFailureCode(diagnostic.Code, attempt)
		}
	}
	if authdiagnostic.HasProviderAuthenticationFailure(outcome.Diagnostics) {
		return scheduleoccurrence.EffectiveFailureCode("provider_authentication_failed", attempt)
	}
	canonicalCode := "provider_output_rejected"
	if len(outcome.Diagnostics) != 0 {
		canonicalCode = outcome.Diagnostics[0].Code
	}
	return scheduleoccurrence.EffectiveFailureCode(canonicalCode, attempt)
}
