package workspacecase

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// Inputs are the launch facts supplied by a workspace scenario. The app
// harness binds them using the same private routing and store as commands.
type Inputs struct {
	InitialSupervisorExecutable string
	RunnerExecutable            string
	SupervisorOptions           pueue.Options
	Environment                 []string
}

type Bind func(Inputs) submission.OperationOptions
