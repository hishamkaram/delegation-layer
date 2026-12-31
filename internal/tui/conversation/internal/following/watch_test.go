package following

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

// screen takes messages one at a time, as the terminal's loop does.
type screen struct {
	t        *testing.T
	messages chan tea.Msg
}

func opened(t *testing.T) (*screen, *session.Tracker) {
	t.Helper()
	shown := &screen{t: t, messages: make(chan tea.Msg)}
	tracker := session.New(context.Background())
	t.Cleanup(func() {
		tracker.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		if err := tracker.JoinReads(ctx); err != nil {
			t.Error(err)
		}
	})
	return shown, tracker
}

func (s *screen) next() tea.Msg {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	select {
	case message := <-s.messages:
		return message
	case <-ctx.Done():
		s.t.Fatal("nothing arrived")
		return nil
	}
}

func (s *screen) publish(message tea.Msg) { s.messages <- message }

func TestRecordsArriveInOrderInBatchesBeforeTheEnd(t *testing.T) {
	shown, tracker := opened(t)
	const count = 1000
	if _, err := Start(tracker, shown.publish, 7, func(_ context.Context, opened func(attach.Submit), emit attach.Emit) app.Attached {
		opened(nil)
		for index := range count {
			if err := emit(record.Record{Omitted: &record.Omitted{StdoutBytes: int64(index)}}); err != nil {
				t.Error(err)
			}
		}
		return app.Attached{Exit: 4}
	}); err != nil {
		t.Fatal(err)
	}
	if first, is := shown.next().(Opened); !is || first.Watch != 7 {
		t.Fatalf("%+v came first", first)
	}
	seen, batches, end := shown.records()
	if len(seen) != count || end.Result.Exit != 4 || end.Err != nil || end.Watch != 7 {
		t.Fatalf("%d records, then %+v", len(seen), end)
	}
	for index, sent := range seen {
		if sent.Omitted.StdoutBytes != int64(index) {
			t.Fatalf("record %d came as number %d", sent.Omitted.StdoutBytes, index)
		}
	}
	if batches >= count {
		t.Fatalf("%d records needed %d messages", count, batches)
	}
}

// records takes every batch up to the end of the watch.
func (s *screen) records() (seen []record.Record, batches int, end Ended) {
	s.t.Helper()
	for {
		switch message := s.next().(type) {
		case Ended:
			return seen, batches, message
		case Batch:
			if len(message.Records) > batchRecords {
				s.t.Fatalf("one batch has %d records", len(message.Records))
			}
			batches++
			seen = append(seen, message.Records...)
		default:
			s.t.Fatalf("%T came between the records", message)
		}
	}
}

func TestStoppingEndsAWatchThatIsAheadOfTheScreen(t *testing.T) {
	shown, tracker := opened(t)
	refused := make(chan error, 1)
	stop, err := Start(tracker, shown.publish, 1, func(ctx context.Context, _ func(attach.Submit), emit attach.Emit) app.Attached {
		for {
			if emitErr := emit(record.Record{Omitted: &record.Omitted{}}); emitErr != nil {
				refused <- emitErr
				return app.Attached{Exit: 1}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	shown.next()
	stop()
	for {
		if _, over := shown.next().(Ended); over {
			break
		}
	}
	if err := <-refused; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestABrokenWatchStillEnds(t *testing.T) {
	shown, tracker := opened(t)
	if _, err := Start(tracker, shown.publish, 1, func(_ context.Context, _ func(attach.Submit), emit attach.Emit) app.Attached {
		if err := emit(record.Record{Omitted: &record.Omitted{}}); err != nil {
			t.Error(err)
		}
		panic("broken")
	}); err != nil {
		t.Fatal(err)
	}
	if _, is := shown.next().(Batch); !is {
		t.Fatal("the record before the fault is lost")
	}
	if end, over := shown.next().(Ended); !over || end.Err == nil {
		t.Fatalf("%+v", end)
	}
}
