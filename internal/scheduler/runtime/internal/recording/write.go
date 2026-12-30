package recording

import (
	"context"
	"fmt"
	"time"

	schedulerelease "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/release"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/projection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Writer struct {
	Store    contract.Store
	Clock    interface{ Now() time.Time }
	Evidence projection.Reader
	Report   func(scheduleoccurrence.Occurrence, string, string)
}

// Release is gated by validated evidence and any quota hold in the same
// owner path; task-local uncertainty retains the reservation instead.
func (w Writer) Release(ctx context.Context, occurrence scheduleoccurrence.Occurrence, release scheduleoccurrence.Release) error {
	if err := scheduleoccurrence.ValidateRelease(release); err != nil {
		return runfailure.StoreError("invalid release", occurrence, prooferr.Classify(task.ErrInvariantFault, err))
	}
	occurrence.Release = &release
	ready, err := w.projectBeforeRelease(ctx, occurrence)
	if err != nil || !ready {
		return err
	}
	return w.recordRelease(ctx, occurrence, release)
}

func (w Writer) readback(ctx context.Context, original scheduleoccurrence.Occurrence) (scheduleoccurrence.Occurrence, error) {
	stored, err := w.Store.GetOccurrence(ctx, original.TaskID)
	if err != nil {
		return scheduleoccurrence.Occurrence{}, runfailure.StoreError("readback", original, err)
	}
	if !scheduleoccurrence.SameOccurrence(stored, original) {
		return scheduleoccurrence.Occurrence{}, fmt.Errorf("%w: changed occurrence identity %s", task.ErrInvariantFault, original.TaskID)
	}
	return stored, nil
}

func (w Writer) Observation(ctx context.Context, occurrence scheduleoccurrence.Occurrence, observation scheduleoccurrence.Observation) error {
	candidate := scheduleoccurrence.OccurrenceObservation{TaskID: occurrence.TaskID, Observation: observation}
	var failed error // Every write fault so far, for a stop that ends the retry.
	for attempt := range 2 {
		err := w.Store.RecordObservation(ctx, candidate)
		if err == nil {
			return nil
		}
		failed = runfailure.Unresolved(failed, err)
		stored, readErr := w.readback(ctx, occurrence)
		if readErr != nil {
			return runfailure.Unresolved(failed, readErr)
		}
		if prooferr.DecisionIs(err, task.ErrInvariantFault) {
			return runfailure.StoreError("observation", occurrence, failed)
		}
		if stored.Observation != nil && !stored.Observation.ObservedAt.Before(observation.ObservedAt) {
			return nil // Store owns monotonic cache replacement, including ties.
		}
		if runfailure.OnlyCauses(err, contract.ErrConflict) {
			w.Report(occurrence, "observe", "conflict")
			return nil
		}
		if ctx.Err() != nil {
			return runfailure.Unresolved(failed, ctx.Err())
		}
		if attempt == 1 {
			return runfailure.StoreError("observation", occurrence, failed)
		}
	}
	return nil
}

func (w Writer) recordRelease(ctx context.Context, occurrence scheduleoccurrence.Occurrence, release scheduleoccurrence.Release) error {
	candidate := scheduleoccurrence.OccurrenceRelease{TaskID: occurrence.TaskID, Release: release}
	var failed error // Every write fault so far, for a stop that ends the retry.
	for attempt := range 2 {
		if err := ctx.Err(); err != nil {
			return runfailure.Unresolved(failed, err)
		}
		err := w.Store.Release(ctx, candidate)
		if err == nil {
			w.Report(occurrence, "release", string(release.Kind))
			return nil
		}
		failed = runfailure.Unresolved(failed, err)
		stored, readErr := w.readback(ctx, occurrence)
		if readErr != nil {
			return runfailure.Unresolved(failed, readErr)
		}
		if prooferr.DecisionIs(err, task.ErrInvariantFault) {
			return runfailure.StoreError("release", occurrence, failed)
		}
		if stored.Release != nil {
			if repeatErr := schedulerelease.CheckRepeatedRelease(*stored.Release, release); repeatErr != nil {
				w.Report(occurrence, "release", "conflict")
			}
			return nil // The immutable winner is never overwritten.
		}
		if attempt == 1 || runfailure.OnlyCauses(err, contract.ErrConflict) {
			return runfailure.StoreError("release", occurrence, failed)
		}
	}
	return nil
}

// Admission cannot pass the reservation until the current outcome's quota
// advice has been installed. Late publication is revisited separately.
func (w Writer) projectBeforeRelease(ctx context.Context, o scheduleoccurrence.Occurrence) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	store, ok := w.Store.(contract.ReliabilityStore)
	if !ok || w.Evidence == nil {
		return true, nil
	}
	projector := projection.Projector{Store: store, Clock: w.Clock, Evidence: w.Evidence}
	stage, err := projector.Publish(ctx, o)
	if err == nil {
		return true, nil
	}
	switch stage {
	case projection.Read:
		return w.releaseProjectionReadError(ctx, o, err)
	case projection.Identity:
		return false, err
	case projection.Record:
		return false, runfailure.StoreError("release projection", o, err)
	case projection.Quota:
		return false, runfailure.StoreError("release quota", o, err)
	}
	return false, runfailure.StoreError("release projection", o, err)
}

func (w Writer) releaseProjectionReadError(ctx context.Context, o scheduleoccurrence.Occurrence, cause error) (bool, error) {
	if runfailure.FatalResultReadError(cause) {
		return false, runfailure.StoreError("release projection", o, cause)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// A task-local evidence fault cannot establish quota safety or release, but
	// it does not revoke admission for unrelated schedules in the same root.
	w.Report(o, "release", "evidence_unavailable")
	return false, nil
}
