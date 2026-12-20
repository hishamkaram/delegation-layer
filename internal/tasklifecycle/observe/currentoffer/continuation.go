package currentoffer

import (
	"context"
	"errors"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

type Reader interface {
	ReadTaskContinuationSession(context.Context, string) (*providerref.ProviderRefRecord, bool, error)
	ReadTaskRunnerReleased(context.Context, string) (bool, error)
	ReadTaskManagedRunnerMigration(context.Context, string) (bool, error)
}

func Read(ctx context.Context, reader Reader, records taskfacts.TaskReadRecords, facts taskfacts.TaskEvidence, catalog commonprovider.Catalog) (*currentview.CurrentContinuation, error) {
	// An accepted outcome is the ordinary predecessor handoff evidence. Only
	// unpublished turns require interruption/budget closure, and a sealed turn
	// must be collected first. The offer never releases a session claim.
	if facts.Inspection == nil || facts.Inspection.Outcome == nil {
		if facts.Seal != nil {
			return nil, nil
		}
		closure, err := lifetimeclosure.ResolveLifetimeClosure(facts.Lifetime)
		if err != nil || (!closure.Closed() && !resumption.HasTerminatedBudgetStop(facts.Stops)) {
			return nil, err
		}
	}
	identity, absent, err := reader.ReadTaskContinuationSession(ctx, records.Request.TaskID)
	if err != nil {
		return nil, err
	}
	_, source, err := sessionref.FromEvidence(records.Request, identity, absent)
	if errors.Is(err, sessionref.ErrPredecessorSessionAbsent) {
		source, err = "", nil
	}
	if err != nil {
		return nil, err
	}
	released, err := reader.ReadTaskRunnerReleased(ctx, records.Request.TaskID)
	if err != nil {
		return nil, err
	}
	launch, err := readCurrentContinuationLaunch(ctx, reader, records)
	if err != nil {
		return nil, err
	}
	cause := currentContinuationCause(facts)

	offer := resumption.Build(records.Request, catalog, resumption.Facts{Cause: cause, Source: source, Launch: launch, RunnerReleased: released})
	for _, stop := range facts.Stops {
		if stop.Request != nil && stop.Request.Cause == "user" {
			offer = resumption.WithUserCancellation(*offer)
		}
	}
	return &currentview.CurrentContinuation{Resumable: offer.Resumable, Mode: offer.Mode, PredecessorTaskID: offer.PredecessorID, SessionSource: offer.SessionSource, Reason: offer.Reason}, nil
}

func readCurrentContinuationLaunch(ctx context.Context, reader Reader, records taskfacts.TaskReadRecords) (resumption.Launch, error) {
	ownership := supervisorrunneridentity.PersistedRunnerOwnership(records.StateRoot, records.Meta)
	if records.Meta.RunnerOwnership == "" {
		migrated, readErr := reader.ReadTaskManagedRunnerMigration(ctx, records.Request.TaskID)
		if readErr != nil {
			return resumption.Launch{}, readErr
		}
		if migrated {
			ownership = taskmeta.RunnerOwnershipManaged
		}
	}
	return resumption.SavedLaunch(records.Meta, ownership), nil
}

func currentContinuationCause(facts taskfacts.TaskEvidence) resumption.ContinuationCause {
	if resumption.HasTerminatedBudgetStop(facts.Stops) {
		return resumption.TimeoutCause(facts.Stops)
	}
	if termination := facts.Lifetime.Termination; termination != nil {
		return resumption.ClosureCause(termination.Cause)
	}
	return resumption.ContinuationInterrupted
}
