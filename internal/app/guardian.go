package app

import (
	"io"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/guardianrun"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// runLifetimeGuardianMode is the composition boundary between scheduler and
// process lifetime ownership. Pueue starts this guardian; the guardian alone
// owns the child worker, containment scope, and durable empty-scope proof.
func runLifetimeGuardianMode(parsed runnerargs.Values, stderr io.Writer, deps Dependencies) error {
	canonicalRoot, err := statepath.ResolveRoot(parsed.Root)
	if err != nil {
		return err
	}
	deps = deps.withCapturedEnvironment().normalized()
	store, err := openStore(canonicalRoot, deps.storeDependencies(), false)
	if err != nil {
		return err
	}
	return guardianrun.Run(store, canonicalRoot, parsed, stderr, guardianRuntime(deps))
}

func guardianRuntime(deps Dependencies) guardianrun.Runtime {
	return guardianrun.Runtime{
		Environment: deps.Environment,
		Maintenance: func() pueue.Options {
			return launchscope.OptionsForEnvironment(deps.SupervisorOptions, deps.withCapturedEnvironment().Environment)
		},
		Workspace: func() workspacesubmission.OperationOptions { return workspaceRuntimeOptions(deps) },
	}
}
