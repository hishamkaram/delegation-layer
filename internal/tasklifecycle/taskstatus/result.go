package taskstatus

import (
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

// StatusResult distinguishes control-plane uncertainty from earlier store faults.
type StatusResult struct {
	projected.Observation
	ControlObservation bool
}
