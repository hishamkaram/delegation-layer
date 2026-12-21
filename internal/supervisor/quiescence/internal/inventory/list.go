package inventory

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type List struct {
	Tasks       []string
	Inspections []string
	Workspaces  []string
}

// Read lists the root's canonical resources. Task identities
// are listed only for a caller that inspects them.
func Read(ctx context.Context, store *taskdir.Store, includeTasks bool) (List, error) {
	var result List
	err := store.WithExistingReadObservation(ctx, func(readContext context.Context) error {
		var readErr error
		if includeTasks {
			result.Tasks, readErr = store.TaskIDs(readContext)
			if readErr != nil {
				return readErr
			}
		}
		result.Inspections, readErr = store.InspectionOperationIDs(readContext)
		if readErr != nil {
			return readErr
		}
		result.Workspaces, readErr = store.WorkspaceOperationIDs(readContext)
		return readErr
	})
	return result, err
}
