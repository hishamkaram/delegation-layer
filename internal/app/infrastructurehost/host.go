package infrastructurehost

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StoreAccess preserves native store opening and caller-owned cleanup custody.
type StoreAccess interface {
	OpenNative(context.Context, string) (*taskdir.Store, error)
	RetainsStore(error, *taskdir.Store) bool
}

// Migration reuses the public migration policy before closing its transition.
type Migration interface {
	MigrateOwn(context.Context, *taskdir.Store, installation.ExecutableLookup, pueue.Options, *infraobservation.PreparationObservation) (infrapreparation.ManualMigrationReport, error)
}

// Host supplies fixed native composition; protocol records retain authority.
type Host struct {
	callbacks hostoptions.Callbacks
	stores    StoreAccess
	migration Migration
}

func NewHost(callbacks hostoptions.Callbacks, stores StoreAccess, migration Migration) Host {
	return Host{callbacks: callbacks, stores: stores, migration: migration}
}

// ClassifyPreparation binds the resident protocol to the application's failure codec.
func (Host) ClassifyPreparation(err error) infrapreparation.PreparationFailure {
	return preparationfailure.Classify(err)
}
