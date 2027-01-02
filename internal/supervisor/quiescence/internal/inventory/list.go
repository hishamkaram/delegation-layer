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
// are listed only for a caller that inspects them. That full read also refuses
// an entry of the workspaces folder that might be hidden work. Its identities
// are not listed, because a workspace's directory proves no closure.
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
		if readErr == nil && includeTasks {
			_, readErr = store.WorkspaceResourceIDs(readContext)
		}
		return readErr
	})
	return result, err
}
