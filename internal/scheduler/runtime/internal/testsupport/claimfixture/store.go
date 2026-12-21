package claimfixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

type Store struct {
	contract.Store
	Claim func(context.Context, scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error)
}

func (s Store) ClaimAndArm(ctx context.Context, claim scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
	return s.Claim(ctx, claim)
}
