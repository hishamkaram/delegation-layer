package plan

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/cgroupref"
)

func validatePlatformPlan(plan Plan) error {
	_, err := cgroupref.DecodePlan(plan.identifier)
	return err
}
