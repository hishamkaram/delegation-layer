package lifetimeread

import (
	"context"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// ControlLifetimeRecords is a read-only view of one validated control lifetime.
// Its methods are valid only inside the transaction callback that created it.
type ControlLifetimeRecords interface {
	Reader
	ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error)
}

// ControlLifetimeObservation contains scoped read facts, not lifecycle
// authority. PreparationOnly means the family owner verified its exact
// pre-submission inventory; it never means a lifetime was closed.
type ControlLifetimeObservation struct {
	Records         ControlLifetimeRecords
	OwnerPresent    bool
	PreparationOnly bool
}
