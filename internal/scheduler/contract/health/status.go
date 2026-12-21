package health

import (
	"time"

	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"
)

type HealthOccurrence struct {
	TaskID     string     `json:"task_id"`
	Due        time.Time  `json:"due"`
	ObservedAt *time.Time `json:"observed_at,omitempty"`
}

// Health is a passive view of derived evidence, including its coverage gaps.
type Health struct {
	ScheduleID              string                             `json:"schedule_id"`
	LastOccurrence          *HealthOccurrence                  `json:"last_occurrence,omitempty"`
	LastCommitted           *HealthOccurrence                  `json:"last_committed,omitempty"`
	ConsecutiveNonCommitted int64                              `json:"consecutive_non_committed"`
	DominantFailureCode     string                             `json:"dominant_failure_code,omitempty"`
	Complete                bool                               `json:"complete"`
	Unresolved              int64                              `json:"unresolved"`
	Hold                    *schedulequota.QuotaHold           `json:"hold,omitempty"`
	HoldDeferred            bool                               `json:"hold_deferred"`
	LastNotification        *schedulehookcontract.Notification `json:"last_notification,omitempty"`
}
