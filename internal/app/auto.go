package app

import (
	"context"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/app/preflightcommand"
)

func preflight(a Arguments, deps Dependencies) commandResult {
	return preflightContext(context.Background(), a, deps)
}

func preflightContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	deps = deps.withCapturedEnvironmentContext(ctx)
	return commandOutcome(preflightcommand.Run(a.Values, func() admissionstatic.StaticOptions { return staticAdmissionOptions(deps) }))
}
