package app

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func observationSupervisorOptions(options pueue.Options, lookup installation.ExecutableLookup, routing configuration.OwnerRouting) superroute.SupervisorOptions {
	return superroute.SupervisorOptions{Options: options, Lookup: lookup, Routing: routing, OpenStore: openNativeSupervisorStore}
}
