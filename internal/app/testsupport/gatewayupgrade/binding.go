// Package gatewayupgrade exercises native upgrades against the application binding selected by each case.
package gatewayupgrade

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/gatewaymaintenance"
)

type Bind func(context.Context, app.Dependencies) gatewaymaintenance.Runtime
