package client

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequestBoundPreparation contacts exactly the checked startup once. A nonzero
// selector requests its immutable initial outcome; zero requests fresh work.
// Returned errors describe only local selection, transport, binding or cleanup.
func RequestBoundPreparation(ctx context.Context, store *taskdir.ReadOnlyStore, expected infrastartup.StartupReference, selection infrapreparation.PreparationRequest) (infrapreparation.PreparationOutcome, error) {
	if err := expected.Validate(); err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	request, pin, err := ownerrpc.Select(ctx, store, ownerframe.PreparationAction(selection.Operation), expected)
	if err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	selection, err = selection.Normalized(pin.RootID(), expected)
	if err != nil {
		return infrapreparation.PreparationOutcome{}, err
	}
	request.Context, request.InitialResultFor = selection.Context, selection.InitialResultFor
	request.Source = selection.Operation.Source
	request.RestartFrom = selection.Operation.RestartFrom
	reply, err := ownerrpc.Contact(ctx, store, pin, request)
	if reply == (ownerframe.OwnerReply{}) {
		return infrapreparation.PreparationOutcome{}, err
	}
	return reply.PreparationOutcome(), err
}

// RequestOtherEstablishment asks A only to establish or match B. The caller
// contacts returned Owner directly; A never executes B's selected operation.
func RequestOtherEstablishment(ctx context.Context, store *taskdir.ReadOnlyStore, expected infrastartup.StartupReference, target infraorigin.Origin, selected infralaunch.LaunchContextReference, initial infrastartup.InitialOperation) (infrapreparation.EstablishedOwner, error) {
	if err := expected.Validate(); err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	if err := initial.Validate(target.RootID()); err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	request, pin, err := ownerrpc.Select(ctx, store, ownerframe.OwnerEnsureOther, expected)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	request.Target = infraorigin.Record{Root: target.Root(), RootID: target.RootID()}
	request.Context, request.Initial = selected, initial.Normalized()
	reply, err := ownerrpc.Classified(ctx, store, pin, request)
	return infrapreparation.EstablishedOwner{Owner: reply.Startup, InitialResultFor: reply.InitialResultFor}, err
}
