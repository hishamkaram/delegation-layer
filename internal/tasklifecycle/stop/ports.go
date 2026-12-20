package stop

import (
	"context"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// ControlClientOpener opens the exact saved endpoint for a task stop. The
// supervisor owner implements endpoint recovery; this workflow owns the client
// until its control command and retained leases finish.
type ControlClientOpener func(context.Context, string, supervisorref.SupervisorRef, infrabinding.SavedBindingSource, pueue.Options, installation.ExecutableLookup) (*pueue.Client, error)
