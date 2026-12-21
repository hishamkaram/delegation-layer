package startupstatus

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// The producer already owns the actual instance lease here. A serving-release
// fence permits ordinary replacement, but cannot abandon a live resident of
// this same explicit restart. Observe its canonical native birth directly;
// the public closure observer would try to reacquire the lease we hold.
func RequireReleasedRestartClosed(ctx context.Context, requested infrastartup.InitialOperation, evidence startupsettlement.Evidence, settled startupsettlement.Record) error {
	previous := evidence.Intent.Inputs.Initial
	if requested.Kind != infrastartup.InitialRuntimeRestart || previous.Kind != infrastartup.InitialRuntimeRestart || requested.RestartFrom != previous.RestartFrom || settled.Reason != startupsettlement.ServingReleased {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	boot, err := bootid.Current()
	if err != nil {
		return err
	}
	if err = evidence.Reobserve(settled, boot, processwatch.ProcessPresent); err != nil {
		return err
	}
	switch bootid.Compare(evidence.Intent.Inputs.BootID, boot) {
	case bootid.Different:
		return nil
	case bootid.Unknown:
		return infraorigin.ErrIdentity
	case bootid.Same:
		return requireReleasedRestartProcessAbsent(evidence.Assumption)
	}
	return infraorigin.ErrIdentity
}

func requireReleasedRestartProcessAbsent(assumption *infrastartup.StartupAssumption) error {
	if assumption == nil {
		return infraorigin.ErrIdentity
	}
	birth, err := assumption.Process.Reference()
	if err != nil {
		return err
	}
	present, err := processwatch.ProcessPresent(birth)
	if err != nil {
		return err
	}
	if present {
		return infraprotocol.ErrOwnerBusy
	}
	return nil
}
