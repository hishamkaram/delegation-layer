package exchangefixture

import (
	"errors"
	"slices"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func UpgradeFailures(err error) []*infraupgrade.UpgradeClientFailureError {
	var result []*infraupgrade.UpgradeClientFailureError
	prooferr.AnyErrorNode(err, func(node error) bool {
		var failure *infraupgrade.UpgradeClientFailureError
		if errors.As(node, &failure) && failure != nil && !slices.Contains(result, failure) {
			result = append(result, failure)
		}
		return false
	})
	return result
}
