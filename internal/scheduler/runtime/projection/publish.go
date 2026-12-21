package projection

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Reader is deliberately separate from Tasks.Observe: this port reads
// existing local evidence and cannot fence, collect, or repair a task.
type Reader interface {
	ReadResult(context.Context, scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error)
}

type Stage uint8

const (
	Read Stage = iota
	Identity
	Record
	Quota
)

type Projector struct {
	Store    contract.ReliabilityStore
	Clock    interface{ Now() time.Time }
	Evidence Reader
}

// Publish binds the result to this task and records it before considering quota.
// The caller owns recovery policy for the failed stage.
func (p Projector) Publish(ctx context.Context, o scheduleoccurrence.Occurrence) (Stage, error) {
	fact, err := p.Evidence.ReadResult(ctx, o)
	if err != nil {
		return Read, err
	}
	if fact.TaskID != o.TaskID {
		return Identity, taskfault.ErrIdentityMismatch
	}
	if err = p.Store.RecordResult(ctx, fact); err != nil {
		return Record, err
	}
	return Quota, p.Store.ConsiderQuotaHold(ctx, o.TaskID, p.Clock.Now().UTC())
}
