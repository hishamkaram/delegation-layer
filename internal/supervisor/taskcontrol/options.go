package taskcontrol

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
)

// TaskSupervisorObservationOptions groups immutable runtime dependencies and
// the caller's actual Store. Generation/bootstrap owners serialize repair;
// pure ready observations acquire no new outer resource.
type TaskSupervisorObservationOptions struct {
	Control          pueue.Options
	Lookup           installation.ExecutableLookup
	RunnerExecutable string
	OpenStore        supervisorconfig.StoreOpener
	Routing          supervisorconfig.OwnerRouting
	Source           infrabinding.SavedBindingSource
}
