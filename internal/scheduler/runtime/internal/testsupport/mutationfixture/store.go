package mutationfixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

type Store struct {
	contract.Store
	OnClaim       func(context.Context, scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error)
	OnRelease     func(context.Context, scheduleoccurrence.OccurrenceRelease) error
	OnObservation func(context.Context, scheduleoccurrence.OccurrenceObservation) error
	OnSkip        func(context.Context, contract.Skip) error
	AfterReadback func() // Runs once a task occurrence has been read.
}

func (s Store) ClaimAndArm(ctx context.Context, claim scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
	if s.OnClaim != nil {
		return s.OnClaim(ctx, claim)
	}
	return s.Store.ClaimAndArm(ctx, claim)
}

func (s Store) GetOccurrence(ctx context.Context, taskID string) (scheduleoccurrence.Occurrence, error) {
	stored, err := s.Store.GetOccurrence(ctx, taskID)
	if s.AfterReadback != nil {
		s.AfterReadback()
	}
	return stored, err
}

func (s Store) Release(ctx context.Context, candidate scheduleoccurrence.OccurrenceRelease) error {
	if s.OnRelease != nil {
		return s.OnRelease(ctx, candidate)
	}
	return s.Store.Release(ctx, candidate)
}

func (s Store) RecordObservation(ctx context.Context, candidate scheduleoccurrence.OccurrenceObservation) error {
	if s.OnObservation != nil {
		return s.OnObservation(ctx, candidate)
	}
	return s.Store.RecordObservation(ctx, candidate)
}

func (s Store) RecordSkip(ctx context.Context, candidate contract.Skip) error {
	if s.OnSkip != nil {
		return s.OnSkip(ctx, candidate)
	}
	return s.Store.RecordSkip(ctx, candidate)
}
