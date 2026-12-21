package retained

import (
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Retains(err error) bool {
	return prooferr.AnyErrorNode(err, func(node error) bool {
		_, ok := node.(interface{ RetainsResidentCleanup() })
		return ok
	})
}
