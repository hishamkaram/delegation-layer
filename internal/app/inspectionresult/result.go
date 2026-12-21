package inspectionresult

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionstop"
	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimediag"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type inspectionWorkerStageError struct {
	stage string
	// uncertain keeps a failed durability proof distinguishable from an
	// ordinary stage failure without exposing the cause's detail.
	uncertain bool
}

func (e *inspectionWorkerStageError) Error() string {
	message := admissionfailure.ErrInspectionWorkerUnavailable.Error() + ": stage=" + e.stage
	if e.uncertain {
		message += ": " + prooferr.ErrUncertainDurability.Error()
	}
	return message
}

func (*inspectionWorkerStageError) Unwrap() error {
	return admissionfailure.ErrInspectionWorkerUnavailable
}

func (e *inspectionWorkerStageError) Is(target error) bool {
	return e.uncertain && target == prooferr.ErrUncertainDurability
}

// PredecessorPrunedStage marks a prospective continuation whose
// worker found its immediate predecessor retired by task retention.
const PredecessorPrunedStage = "predecessor-pruned"

// inspectionPredecessorPrunedOnly reports whether every cause of a supervised
// inspection failure is the worker's own predecessor-pruned refusal. Any
// joined cleanup, lifetime, project-custody or context fault fails the whole
// predicate, so the worker records an ordinary unavailable result instead.
func inspectionPredecessorPrunedOnly(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !inspectionPredecessorPrunedOnly(cause) {
				return false
			}
		}
		return true
	}
	var staged *inspectionWorkerStageError
	return errors.As(err, &staged) && staged.stage == PredecessorPrunedStage
}

func Failure(stage string) error {
	return &inspectionWorkerStageError{stage: stage}
}

// Cause sanitizes cause like Failure
// but keeps a failed durability proof classified, so a retry is not mistaken
// for an ordinary unavailable worker.
func Cause(stage string, cause error) error {
	return &inspectionWorkerStageError{stage: stage, uncertain: errors.Is(cause, prooferr.ErrUncertainDurability)}
}

func Stage(err error, fallback string) string {
	var staged *inspectionWorkerStageError
	if errors.As(err, &staged) && staged.stage != "" {
		return staged.stage
	}
	return fallback
}

func Public(err error) error {
	var staged *inspectionWorkerStageError
	if errors.As(err, &staged) && staged.stage != "" {
		return staged
	}
	return admissionfailure.ErrInspectionWorkerUnavailable
}

// CompleteEligible publishes the worker's eligible result. The
// worker succeeds only for an eligible pair proven durable. A pair that is
// durable beside a staged file an attempt published but could not remove
// reports that cleanup as a diagnostic and still succeeds; any other
// completion error fails the worker.
func CompleteEligible(ctx context.Context, operation *inspectionop.Operation, facts json.RawMessage, completedAt time.Time, report func(error)) error {
	err := operation.CompleteContext(ctx, inspectioncontract.ResultEligible, facts, completedAt)
	if reportCompletionStageCleanup(err, report) {
		return nil
	}
	if err != nil {
		return Cause("complete-success", err)
	}
	return nil
}

// reportCompletionStageCleanup reports the staged-cleanup diagnostic of a
// completion whose records are proven durable, and whether err was exactly
// such a completion.
func reportCompletionStageCleanup(err error, report func(error)) bool {
	cleanup := inspectionop.CompletionStageCleanup(err)
	if cleanup == nil {
		return false
	}
	observationdiag.Report(report, errors.New(lifetimediag.Line("inspection completion stage cleanup", cleanup)))
	return true
}

// failedInspectionCompletion is the worker's failure after it completed a
// failed run: the original stage once its completion is durable, including
// one durable beside only a staged-cleanup fault, which it reports; a
// completion that is not durable fails as complete-failure.
func failedInspectionCompletion(err error, stage string, report func(error)) error {
	if err != nil && !reportCompletionStageCleanup(err, report) {
		return Cause("complete-failure", err)
	}
	return Failure(stage)
}

// SettleFailure completes a failed supervised run. A failed proof or
// stop transaction publishes no completion. The caller's deferred owners
// release any retained lock and close lifetime and maintenance independently.
func SettleFailure(ctx context.Context, operation *inspectionop.Operation, workErr, stopErr error, report func(error)) error {
	stage := Stage(workErr, "run-inspection")
	if stopErr != nil {
		stage = "stop-inspection"
		if errors.Is(stopErr, task.ErrStageCleanup) {
			observationdiag.Report(report, errors.New(lifetimediag.Line("inspection stop stage cleanup", stopErr)))
		}
	}
	if runErr := errors.Join(workErr, stopErr); errors.Is(runErr, prooferr.ErrUncertainDurability) || inspectionstop.JournalFailed(stopErr) {
		return Cause(stage, runErr)
	}
	if stopErr == nil && inspectionPredecessorPrunedOnly(workErr) {
		return CompletePredecessorRefusal(ctx, operation, report)
	}
	return CompleteFailure(ctx, operation, stage, report)
}

// CompletePredecessorRefusal durably records the worker's
// predecessor-pruned refusal beside its unavailable result. An expired
// operation keeps the ordinary expired completion; the worker still fails.
func CompletePredecessorRefusal(ctx context.Context, operation *inspectionop.Operation, report func(error)) error {
	if operation == nil || ctx == nil || operation.Expired(time.Now()) {
		return CompleteFailure(ctx, operation, PredecessorPrunedStage, report)
	}
	err := operation.CompletePredecessorRefusalContext(ctx, time.Now())
	if prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) {
		return CompleteFailure(ctx, operation, PredecessorPrunedStage, report)
	}
	return failedInspectionCompletion(err, PredecessorPrunedStage, report)
}

func CompleteFailure(ctx context.Context, operation *inspectionop.Operation, stage string, report func(error)) error {
	if operation == nil || ctx == nil {
		return Failure(stage)
	}
	now := time.Now()
	reason := inspectioncontract.ResultUnavailable
	if operation.Expired(now) {
		reason = inspectioncontract.ResultExpired
		// Expiry cancels the worker's observation context, but the worker still
		// owns sealing that already-observed terminal fact. WithoutCancel keeps
		// values while taskdir applies the single bounded persistence fallback.
		ctx = context.WithoutCancel(ctx)
	}
	return failedInspectionCompletion(operation.CompleteContext(ctx, reason, nil, now), stage, report)
}
