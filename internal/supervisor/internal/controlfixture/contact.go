package controlfixture

import (
	"context"
	"errors"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type ControlRoutingFunc func(context.Context, *taskdir.Store) (infradisposition.Disposition, error)

func (f ControlRoutingFunc) EnsurePrivate(ctx context.Context, store *taskdir.Store, _ infralaunch.LaunchContext) (infradisposition.Disposition, error) {
	return f(ctx, store)
}

func (ControlRoutingFunc) RecoverSaved(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, errors.New("unexpected saved routing")
}

func (ControlRoutingFunc) PrepareContinuation(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, errors.New("unexpected continuation routing")
}

func (ControlRoutingFunc) MigrateOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, errors.New("unexpected manual migration")
}
