package stopbinding

import (
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
)

// QueueOnly preserves the queue-only stop path before native launch and for historical records.
func QueueOnly(evidence lifetimeclosure.LifetimeEvidence) bool {
	return evidence.Intent == nil && evidence.Registration == nil
}
