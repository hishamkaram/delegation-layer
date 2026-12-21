package warmhost

import (
	"context"
	"errors"
	"os"
	"runtime/debug"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This existing EntryHost component port models completed supervisor preparation
// with a controlled WarmReuse result. It does not prove actual Pueue readiness.
// Native birth, lease, publication, authenticated IPC and stop remain real.
type Host struct{}

func (Host) ValidateEstablishment(_ context.Context, _ *taskdir.Store, initial infrastartup.InitialOperation) error {
	if initial.Kind == infrastartup.InitialRuntimeRestart {
		return errors.New("unexpected runtime restart establishment")
	}
	return nil
}

func (Host) ValidateRunner(ctx context.Context, root, runner string, info *debug.BuildInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if root == "" || runner == "" || info == nil {
		return os.ErrInvalid
	}
	return nil
}

func (Host) EnsureOwnRoot(context.Context, infrastructure.Operation, infralaunch.LaunchContext, infrastructure.ResidentGuards, infrastructure.DaemonWaitOwner) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
}

func (Host) RecoverSaved(context.Context, infrastructure.Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, infrastructure.ResidentGuards, infrastructure.DaemonWaitOwner) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, errors.New("unexpected saved recovery")
}

func (Host) PrepareContinuation(context.Context, infrastructure.Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, infrastructure.ResidentGuards, infrastructure.DaemonWaitOwner) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, errors.New("unexpected continuation")
}

func (Host) MigrateOwnRoot(context.Context, infrastructure.Operation, infralaunch.LaunchContext, infrastructure.ResidentGuards, infrastructure.DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, errors.New("unexpected migration")
}

func (Host) PrepareRuntimeRestart(context.Context, infrastructure.Operation, infralaunch.LaunchContext, infrastartup.StartupReference, infrastructure.ResidentGuards, infrastructure.DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, errors.New("unexpected runtime restart")
}

func (Host) ObserveRuntimeRestartCustody(context.Context, infrastructure.Operation, infralaunch.LaunchContext, infrastructure.DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error) {
	return infrarestart.RuntimeRestartCustodyUnknown, errors.New("unexpected runtime restart preflight")
}

func (Host) ClassifyPreparation(error) infrapreparation.PreparationFailure {
	return infrapreparation.PreparationFailure{}
}
