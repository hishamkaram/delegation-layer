package configuration

import (
	"context"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// OwnerRouting is the application-composed preparation boundary. The caller
// borrows its actual Store throughout contact; only the resident may run the
// canonical start-capable preparation. A reply is not a ready Pueue client.
// Unknown contact outcomes must remain errors, never replay or local fallback.
type OwnerRouting interface {
	EnsurePrivate(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, error)
	RecoverSaved(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error)
	PrepareContinuation(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error)
	MigrateOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error)
}
