package pulse

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse/internal/interval"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse/internal/testsupport/pulseclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse/internal/testsupport/pulsemonitor"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse/internal/testsupport/waitfixture"

	"github.com/go-co-op/gocron/v2"
	"github.com/jonboulle/clockwork"
)

type sourceFixture struct {
	source    *Source
	scheduler gocron.Scheduler
	monotonic *clockwork.FakeClock
	wall      *pulseclock.Wall
	clock     interval.Clock
	armed     <-chan *pulseclock.Timer
	monitor   *pulsemonitor.Completion
}

func producerFixture(t *testing.T, monitor *pulsemonitor.Completion) sourceFixture {
	t.Helper()
	anchor := time.Date(2026, time.November, 1, 12, 0, 0, 0, time.UTC)
	monotonic := clockwork.NewFakeClockAt(anchor)
	wall := &pulseclock.Wall{Clock: monotonic}
	recorded := &pulseclock.Recorder{Clock: wall, Armed: make(chan *pulseclock.Timer, 32)}
	clock := interval.New(recorded, anchor, monotonic.Since)
	scheduler, err := gocron.NewScheduler(gocron.WithClock(clock), gocron.WithMonitor(monitor))
	if err != nil {
		t.Fatal(err)
	}
	source, err := newSource(scheduler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := source.Close(); err != nil {
			t.Error(err)
		}
	})
	return sourceFixture{
		source: source, scheduler: scheduler, monotonic: monotonic, wall: wall,
		clock: clock, armed: recorded.Armed, monitor: monitor,
	}
}

func (f sourceFixture) step(t *testing.T) {
	t.Helper()
	timer := waitfixture.Await(t, f.armed)
	if timer.Duration != time.Second {
		t.Fatalf("next pulse delay=%s, want one second", timer.Duration)
	}
	f.monotonic.Advance(time.Second)
	f.awaitCompleted(t)
}

func (f sourceFixture) awaitCompleted(t *testing.T) {
	t.Helper()
	waitfixture.Await(t, f.monitor.Completed)
	// The callback can finish while GoCron's accepted completion handler still
	// prunes schedules. Cross its owner loop before advancing the fake clock.
	if jobs := f.scheduler.Jobs(); len(jobs) != 1 {
		t.Fatalf("producer has %d jobs after completion, want one interval job", len(jobs))
	}
}
