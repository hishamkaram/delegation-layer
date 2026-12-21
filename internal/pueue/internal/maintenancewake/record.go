package maintenancewake

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// Record is the durable wake-up state for optional
// queue cleanup. Delegate task and inspection journals remain the sole removal
// authority; this record only makes callback delivery and retries crash
// recoverable. The queue-maintenance election lock is the sole live-owner
// authority.
type Record struct {
	SchemaVersion int    `json:"schema_version"`
	Requested     uint64 `json:"requested"`
	Attempted     uint64 `json:"attempted"`
	Completed     uint64 `json:"completed"`
	FullRequested uint64 `json:"full_requested"`
	FullCompleted uint64 `json:"full_completed"`
}

type Wake struct {
	Requested     uint64
	Attempted     uint64
	FullRequested uint64
}

func (record *Record) Request(full bool) error {
	if record.Requested == ^uint64(0) {
		return fmt.Errorf("%w: private queue maintenance generation exhausted", protocol.ErrConfiguration)
	}
	record.Requested++
	if full {
		record.FullRequested = record.Requested
	}

	return nil
}

func (record Record) Wake() Wake {
	return Wake{
		Requested:     record.Requested,
		Attempted:     record.Attempted,
		FullRequested: record.FullRequested,
	}
}

func (record Record) Pending() bool { return record.Requested > record.Attempted }

func (record Record) Begin(force, eventPending bool) (target uint64, full, run bool) {
	target = record.Requested
	full = force || record.FullRequested > record.FullCompleted
	run = force || record.Pending() || eventPending
	return target, full, run
}

func (record *Record) Finish(target uint64, full, succeeded bool) (pending bool) {
	if target > record.Attempted {
		record.Attempted = target
	}
	if succeeded && target > record.Completed {
		record.Completed = target
	}
	if succeeded && full && record.FullRequested <= target && record.FullRequested > record.FullCompleted {
		record.FullCompleted = record.FullRequested
	}
	pending = record.Pending()
	return pending
}

func (record Record) validGenerations() bool {
	return record.Completed <= record.Attempted && record.Attempted <= record.Requested &&
		record.FullCompleted <= record.Completed && record.FullCompleted <= record.FullRequested && record.FullRequested <= record.Requested
}
