package cleanupclaim

import (
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Retained(cause error) bool {
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		if _, retained := node.(interface{ RetainsResidentCleanup() }); retained {
			return true
		}
		retained, ok := node.(interface{ RetainedStore() *taskdir.Store })
		return ok && retained.RetainedStore() != nil
	})
}
