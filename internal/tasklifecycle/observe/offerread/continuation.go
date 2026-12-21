package offerread

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interruption"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

func ReadTimeoutRecords(td *taskdir.TaskDir) ([]taskfacts.StopRecord, error) {
	if td == nil {
		return nil, errors.New("nil task directory")
	}
	return td.ReadStopRecords()
}

func ObserveTimeoutContinuation(root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, catalog commonprovider.Catalog) (*resumption.ContinuationOffer, error) {
	return ObserveTimeoutContinuationContext(context.Background(), root, td, req, meta, catalog)
}

func ObserveTimeoutContinuationContext(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, catalog commonprovider.Catalog) (*resumption.ContinuationOffer, error) {
	records, err := ReadTimeoutRecords(td)
	if err != nil {
		return nil, err
	}
	return ObserveTimeoutContinuationWithRecordsContext(ctx, root, td, req, meta, records, catalog)
}

func ObserveTimeoutContinuationWithRecords(root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, records []taskfacts.StopRecord, catalog commonprovider.Catalog) (*resumption.ContinuationOffer, error) {
	return ObserveTimeoutContinuationWithRecordsContext(context.Background(), root, td, req, meta, records, catalog)
}

func ObserveTimeoutContinuationWithRecordsContext(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, records []taskfacts.StopRecord, catalog commonprovider.Catalog) (*resumption.ContinuationOffer, error) {
	ended, err := runnerCannotStart(ctx, td, records)
	if err != nil || !ended {
		return nil, err
	}
	runnerReleased, err := td.RunnerLeaseReleased()
	if err != nil {
		return nil, err
	}
	return observeWithRunner(ctx, root, td, req, meta, records, catalog, runnerReleased)
}

// runnerCannotStart reports durable evidence that no runner can still acquire
// the task's run lease: a terminated deadline stop or a validated lifetime
// closure. Every continuation offer requires one of them. Without it the lease
// probe would only compete with a runner reaching PrepareStart, whose single
// nonblocking acquisition then fails and closes the turn as interrupted, so
// passive observation does not probe at all.
func runnerCannotStart(ctx context.Context, td guardianclosure.ClosureRecords, records []taskfacts.StopRecord) (bool, error) {
	if resumption.HasTerminatedBudgetStop(records) {
		return true, nil
	}
	_, err := guardianclosure.ReadClosureProof(ctx, td)
	if errors.Is(err, guardianclosure.ErrProofPending) {
		return false, nil
	}
	return err == nil, err
}

// observeWithRunner observes the automatic continuation
// offer for a terminated budget stop or, without one, for a closure-proven
// unpublished turn whose recorded termination cause decides between a timeout
// and an interruption. Callers check the published outcome first. The offer is
// derived first so its eligibility or session error stays authoritative; only
// a derived offer reads the validated user stop that suppresses automatic
// resume guidance.
func observeWithRunner(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, records []taskfacts.StopRecord, catalog commonprovider.Catalog, runnerReleased bool) (*resumption.ContinuationOffer, error) {
	offer, err := observeSilenceContinuation(ctx, root, td, req, meta, catalog, runnerReleased)
	if err != nil {
		return nil, err
	}
	if offer != nil {
		// A validated native closure carries the cause even when the runner sealed
		// before a later queue observation could annotate its stop request.
	} else if resumption.HasTerminatedBudgetStop(records) {
		offer, err = observeBudgetContinuation(ctx, root, td, req, meta, records, catalog, runnerReleased)
	} else {
		offer, err = observeInterruptedContinuation(ctx, root, td, req, meta, catalog, runnerReleased)
	}
	if err != nil || offer == nil {
		return nil, err
	}
	cancelled, err := td.UserStopRequestedContext(ctx)
	if err != nil {
		return nil, err
	}
	if !cancelled {
		return offer, nil
	}
	return resumption.WithUserCancellation(*offer), nil
}

func observeBudgetContinuation(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, records []taskfacts.StopRecord, catalog commonprovider.Catalog, runnerReleased bool) (*resumption.ContinuationOffer, error) {
	if req == nil || !resumption.HasTerminatedBudgetStop(records) {
		return nil, nil
	}
	source, err := observedSessionSource(td, req)
	if err != nil {
		return nil, err
	}
	launch, err := observeContinuationLaunch(ctx, root, td, meta)
	if err != nil {
		return nil, err
	}
	return launch.Timeout(req, records, catalog, source, runnerReleased), nil
}

// observedSessionSource resolves an offer's session through the canonical
// continuation resolver. Only a genuinely absent session means "no source";
// every other fault stays an error so an offer is never built on bad evidence.
func observedSessionSource(td *taskdir.TaskDir, req *taskspec.TaskRecord) (sessionref.ContinuationSessionSource, error) {
	_, source, err := sessionref.ResolveContinuationSession(td, req)
	if errors.Is(err, sessionref.ErrPredecessorSessionAbsent) {
		return "", nil
	}
	return source, err
}

// observeInterruptedContinuation recognizes a turn whose canonical native
// lifetime closed after the runner released its lease, with no seal or
// outcome. The closure's validated termination cause classifies it, so the
// result never depends on a derived stop annotation or an earlier status
// poll. Queue state is never evidence. A held runner lease may still seal.
func observeInterruptedContinuation(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, catalog commonprovider.Catalog, runnerReleased bool) (*resumption.ContinuationOffer, error) {
	if req == nil || !runnerReleased {
		return nil, nil
	}
	proof, closed, err := interruption.ClosureInterruption(ctx, td)
	if err != nil || !closed {
		return nil, err
	}
	source, err := observedSessionSource(td, req)
	if err != nil {
		return nil, err
	}
	launch, err := observeContinuationLaunch(ctx, root, td, meta)
	if err != nil {
		return nil, err
	}
	return resumption.Build(req, catalog, resumption.Facts{Cause: resumption.ClosureCause(proof.TerminationCause()), Source: source, Launch: launch, RunnerReleased: runnerReleased}), nil
}

func observeContinuationLaunch(ctx context.Context, root string, td *taskdir.TaskDir, meta *taskmeta.MetaRecord) (resumption.Launch, error) {
	if meta == nil {
		return resumption.Launch{}, nil
	}
	ownership, err := supervisorrunneridentity.RunnerOwnershipForTaskContext(ctx, root, td, meta)
	if err != nil {
		return resumption.Launch{}, err
	}
	return resumption.SavedLaunch(meta, ownership), nil
}

func observeSilenceContinuation(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, catalog commonprovider.Catalog, runnerReleased bool) (*resumption.ContinuationOffer, error) {
	if req == nil || !runnerReleased {
		return nil, nil
	}
	proof, err := guardianclosure.ReadClosureProof(ctx, td)
	if errors.Is(err, guardianclosure.ErrProofPending) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if proof.TerminationCause() != silencepolicy.StopCauseOutputSilence {
		return nil, nil
	}
	source, err := observedSessionSource(td, req)
	if err != nil {
		return nil, err
	}
	launch, err := observeContinuationLaunch(ctx, root, td, meta)
	if err != nil {
		return nil, err
	}
	offer := resumption.Build(req, catalog, resumption.Facts{Cause: resumption.ContinuationIdleTimedOut, Source: source, Launch: launch, RunnerReleased: runnerReleased})
	inspection, err := td.InspectContext(ctx)
	if err != nil {
		return nil, err
	}
	if inspection.SealExists && inspection.Outcome == nil {
		offer.RequireCollection()
	}
	return offer, nil
}
