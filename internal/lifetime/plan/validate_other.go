//go:build !linux

package plan

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func validatePlatformPlan(Plan) error {
	return scopeerr.ErrUnsupported
}
