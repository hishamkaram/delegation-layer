package app

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"

	"github.com/hishamkaram/delegation-layer/internal/app/gatewaymaintenance"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"
)

func runGatewayCLI(ctx context.Context, a Arguments, deps Dependencies, stdout, stderr io.Writer) int {
	input := gatewayoptions.Dependencies{RegisterProfile: activation.RegisterProfile}
	if deps.Gateway != nil {
		input = *deps.Gateway
	}
	catalog := deps.Catalog
	if catalog.IsZero() {
		catalog = nativecatalog.New()
	}
	input.Predicates = catalog.Registry()
	if input.Environment == nil {
		input.Environment = deps.Environment
	}
	if input.Input == nil {
		input.Input = deps.Input
	}
	if input.NativeMaintenance == nil {
		input.NativeMaintenance = gatewayMaintenance(deps.normalized())
	}
	return gatewaycommand.Run(ctx, a.Gateway, a.Root, a.JSON, stdout, stderr, input)
}

func gatewayMaintenance(deps Dependencies) gatewaymaintenance.Runtime {
	return gatewaymaintenance.Runtime{Invocation: deps.invocationSource, Upgrade: upgradeRuntime(deps), Registry: func() predicate.Registry { return deps.storeDependencies().registry() }}
}
