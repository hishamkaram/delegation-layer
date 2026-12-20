package taskfacts

import (
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
)

// StopRecord is one validated durable stop request and its optional
// supervisor response and termination observation. A nil optional field is
// an unknown/unrecorded fact, not a negative observation.
type StopRecord struct {
	Request     *stoprecord.StopRequestRecord
	Reply       *stoprecord.StopReplyRecord
	Observation *stoprecord.StopObservedRecord
}
