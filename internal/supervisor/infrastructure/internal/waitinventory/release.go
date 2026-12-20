package waitinventory

import (
	"context"
	"errors"

	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequireServingReleased accepts a live predecessor only with its own
// validated serving-release fence. Any other live predecessor contradicts its
// settlement and fails closed instead of becoming a refusal.
func RequireServingReleased(evidence startupsettlement.Evidence, settlement startupsettlement.Record, bootID string, present startupsettlement.ProcessProbe) error {
	if err := evidence.Reobserve(settlement, bootID, present); err != nil {
		return err
	}
	if settlement.Reason != startupsettlement.ServingReleased {
		return errors.Join(task.ErrEvidenceFault, infraorigin.ErrIdentity)
	}
	return nil
}

// CountReleased counts live same-boot predecessors only after each release
// fence matches. The caller withholds this provisional count until proof succeeds.
func CountReleased(ctx context.Context, tx startupsettlement.HistoryProof, reader startupread.OwnerReader, pin taskdir.RootPin, current infrastartup.StartupReference) (int, error) {
	released := 0
	err := ObserveCustodians(ctx, tx, reader, pin, current, func(evidence startupsettlement.Evidence, settlement startupsettlement.Record, bootID string) error {
		if releaseErr := RequireServingReleased(evidence, settlement, bootID, tx.Native().ProcessPresent); releaseErr != nil {
			return releaseErr
		}
		released++
		return nil
	})
	return released, err
}
