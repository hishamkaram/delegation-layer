package inspectionqueue

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scheduling"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	repairinspectionqueue "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/inspectionqueue"
	supervisorsubmission "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/submissionclaim"
)

// submitInspectionOnceWithState submits operation at most once. A
// submission that stands despite its attempt's error, such as a matched row
// whose receipt published but whose staged file was not removed, reports that
// stage cleanup fault through reportStageCleanup instead of failing.
func SubmitOnce(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, runner, root string, reportStageCleanup func(error)) (Submission, error) {
	// A claimed guard is an earlier attempt whose gate already proved: this
	// attempt only observes it and contacts no supervisor.
	claimed, err := operation.SubmissionClaimedContext(ctx)
	if err != nil {
		return Submission{}, err
	}
	if claimed {
		return Submission{}, nil
	}
	if err = operation.CheckLaunchPermission(ctx); err != nil {
		return Submission{}, err
	}
	// The recorded worker path and any canonical managed-successor
	// authorization are checked before handing the create-once launch to the
	// supervisor. Installed executable contents remain owned by the user
	// installation.
	if err = repairinspectionqueue.ValidateInspectionRunner(operation, runner); err != nil {
		return Submission{}, err
	}
	observation, claim, submitErr := submitInspectionWithClaim(ctx, operation, supervisor, runner, root)
	if pending := supervisorstaged.PendingInspectionCommand(submitErr); pending != nil {
		// The submission may have timed out in its verification, add, or
		// reconciliation command. Returning its pending owner keeps the
		// supervisor lease until completion without extending admission.
		return Submission{}, submitErr
	}
	submission := Submission{
		TerminalEventRegistrationKnown: observation.TerminalEventRegistrationKnown,
		TerminalEventRegistered:        observation.TerminalEventRegistered,
	}
	if observation.Pending != nil {
		if supervisorstaged.PendingInspectionCommand(submitErr) == nil {
			submitErr = errors.Join(submitErr, &pueue.InFlightError{Pending: observation.Pending})
		}
		return submission, submitErr
	}
	if journalfault.ReadFault(submitErr) {
		// The callback runs after matching the row. Its failed journal
		// transaction may still hold the lock needed by observation.
		return Submission{}, submitErr
	}
	if !claim.observable(submitErr) {
		// A refusal or an independent cleanup fault on a lost claim must
		// reach the caller instead of being polled to expiry.
		return Submission{}, submitErr
	}
	if observation.Matched {
		reportSubmissionStageCleanup(reportStageCleanup, submitErr)
		return submission, nil
	}
	if ctx.Err() != nil {
		return submission, errors.Join(submitErr, ctx.Err())
	}
	// The guard is claimed, by this attempt before an add whose completion is
	// unknown or by a concurrent submitter first (ErrAlreadySubmitted). Only
	// observational reconciliation follows; no failure path resubmits.
	reportSubmissionStageCleanup(reportStageCleanup, submitErr)
	return submission, nil
}

// reportReplacedStageCleanup reports the stage cleanup fault replaced carried
// when a durable reread returns returned in its place, so the diagnostic is
// not lost with the error it rode on. A returned error that still carries a
// stage cleanup fault, such as replaced itself, keeps it and nothing is
// reported.
func ReportReplacedStageCleanup(report func(error), replaced, returned error) {
	if !errors.Is(returned, task.ErrStageCleanup) {
		reportSubmissionStageCleanup(report, replaced)
	}
}

// reportSubmissionStageCleanup reports an attempt's stage cleanup failure
// when the submission stands, as the guardian reports a write attempt's.
func reportSubmissionStageCleanup(report func(error), err error) {
	if errors.Is(err, task.ErrStageCleanup) {
		report(err)
	}
}

// inspectionClaim is what the submission's claim callback did: never ran, or
// returned its permit or its failure.
type inspectionClaim struct {
	ran bool
	err error
}

// observable reports whether a submission may exist to observe: this attempt
// claimed the guard, or it cleanly lost the claim to a concurrent submitter.
func (c inspectionClaim) observable(submitErr error) bool {
	return c.ran && (c.err == nil || submissionclaim.CleanLoss(c.err, submitErr))
}

// submitInspectionWithClaim submits operation under the supervisor gate,
// claiming its create-once guard only immediately before the add. It returns
// what the claim did beside the submission's result.
func submitInspectionWithClaim(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, runner, root string) (queueobservation.InspectionObservation, inspectionClaim, error) {
	record := operation.Request()
	// The guard is claimed only after the supervisor gate proves and under
	// the queue identity lease, immediately before the add, so a gate or
	// lease that cannot be obtained leaves it unclaimed and a retry repeats
	// the proof. A concurrent attempt that claimed it first leaves this one
	// observing.
	var disposition inspectionClaim
	claim := func(locked context.Context) (pueue.InspectionSubmissionPermit, error) {
		disposition.ran = true
		permit, permitErr := operation.ClaimSubmissionContext(locked, time.Now())
		if permitErr != nil {
			disposition.err = permitErr
			return nil, permitErr
		}
		return permit, nil
	}
	launch := guardedInspectionLaunch(runner, root)
	identity := record.SupervisorIdentity()
	commit := func(observation queueobservation.InspectionObservation) error {
		if err := operation.RecordReceiptContext(ctx, observation.Job.ID); err != nil {
			return inspectionLaunchOutcome(err)
		}
		return inspectionLaunchOutcome(operation.CheckLaunchPermission(ctx))
	}
	var observation queueobservation.InspectionObservation
	var submitErr error
	if scheduling.Concurrent(root, record.Binding) && record.Group == "default" {
		observation, submitErr = supervisor.SubmitConcurrentInspectionStagedWithClaim(ctx, claim, identity, launch, supervisorsubmission.SubmissionGate(root), commit)
	} else {
		observation, submitErr = supervisor.SubmitInspectionStagedWithClaim(ctx, claim, identity, launch, supervisorsubmission.SubmissionGate(root), commit)
	}
	return observation, disposition, submitErr
}

func guardedInspectionLaunch(runner, root string) queueprotocol.Launch {
	return queueprotocol.Launch{
		RunnerExecutable: runner,
		RootPath:         root,
		// Every inspection worker needs the guardian's independent empty-scope
		// proof. The immutable runner ownership still controls whether the child
		// may consume the saved add receipt; custom runners reconcile the exact
		// queue row instead.
		Supervised: true,
	}
}
