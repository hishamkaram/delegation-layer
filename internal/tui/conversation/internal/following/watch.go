// Package following brings the records of one watch to the screen, a batch at a
// time, so a task that writes much does not flood it.
package following

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

const (
	// waitingRecords is how far a watch may be ahead of the screen.
	waitingRecords = 16
	batchRecords   = 64
)

// The messages name their watch, because an earlier one can still send some.
type (
	// Opened comes before every record.
	Opened struct {
		Watch uint64
		Opening
	}
	Batch struct {
		Watch   uint64
		Records []record.Record
	}
	// Ended is the last message of a watch. Err means that it broke down.
	Ended struct {
		Watch  uint64
		Result app.Attached
		Err    error
	}
)

// Opening is the way to send the task a message, and what its folder kept that
// was not sent yet. Unread says why that could not be read.
type Opening struct {
	Submit attach.Submit
	// Unread says why what was not sent before could not be read.
	Unread error
}

// Attach follows one task until it ends or the context does.
type Attach func(ctx context.Context, opened func(Opening), emit attach.Emit) app.Attached

// Start begins a watch as a read of the session. The returned function ends it.
func Start(tracker *session.Tracker, publish func(tea.Msg), watch uint64, run Attach) (stop context.CancelFunc, err error) {
	ctx, cancel := context.WithCancel(tracker.ReadContext())
	var result app.Attached
	_, err = tracker.Start(session.Read, session.Reference{Description: "watching a task"}, func(context.Context) error {
		result = follow(ctx, publish, watch, run)
		return nil
	}, func(_ uint64, failed error) {
		cancel()
		publish(Ended{Watch: watch, Result: result, Err: failed})
	})
	if err != nil {
		cancel()
		return nil, err
	}
	return cancel, nil
}

func follow(ctx context.Context, publish func(tea.Msg), watch uint64, run Attach) app.Attached {
	ctx, cancel := context.WithCancel(ctx)
	records, published := make(chan record.Record, waitingRecords), make(chan struct{})
	go func() {
		defer close(published)
		for {
			batch := next(records)
			if len(batch) == 0 {
				return
			}
			publish(Batch{Watch: watch, Records: batch})
		}
	}()
	// These also run if the watch breaks down.
	defer func() {
		close(records)
		<-published
		cancel()
	}()
	return run(ctx, func(opening Opening) { publish(Opened{Watch: watch, Opening: opening}) }, func(sent record.Record) error {
		select {
		case records <- sent:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// next waits for one record and takes those that are there already. It returns
// none after the last.
func next(records <-chan record.Record) []record.Record {
	first, more := <-records
	if !more {
		return nil
	}
	batch := []record.Record{first}
	for len(batch) < batchRecords {
		select {
		case sent, open := <-records:
			if !open {
				return batch
			}
			batch = append(batch, sent)
		default:
			return batch
		}
	}
	return batch
}
