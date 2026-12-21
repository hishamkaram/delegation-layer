// Package journal selects the acting or report handles for one workspace journal read.
package journal

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// Loaders are the handles a check reads its journals through: acting
// handles prove what they return, report handles only describe it.
type Loaders struct {
	Operation func(context.Context, *taskdir.Store, string) (*workspaceoperation.Operation, error)
	Resource  func(context.Context, *taskdir.Store, string) (*workspaceresource.Resource, error)
}

func Acting() Loaders {
	return Loaders{Operation: workspaceoperation.LoadOperation, Resource: workspaceresource.LoadResource}
}

func Report() Loaders {
	return Loaders{Operation: workspaceoperation.LoadOperationReport, Resource: workspaceresource.LoadResourceReport}
}

// For selects the handles for reading: only a proving reading acts.
func For(reading taskdir.ControlReading) Loaders {
	if reading == taskdir.ProveControlReads {
		return Acting()
	}
	return Report()
}
