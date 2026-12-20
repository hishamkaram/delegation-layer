package storecustody

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Retained(cause error, store *taskdir.Store) bool {
	if taskdir.CleanupRetainsStore(cause, store) {
		return true
	}
	// Keep the application's existing virtual workspace-owner error view.
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		var workspaceCleanup *workspaceuse.CleanupError
		return errors.As(node, &workspaceCleanup) && workspaceCleanup != nil && workspaceCleanup.RetainedStore() == store
	})
}
